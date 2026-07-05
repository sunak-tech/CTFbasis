package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/google/uuid"
	sqlc "github.com/sunak-tech/CTFbasis/api/db/sqlc"
	"github.com/sunak-tech/CTFbasis/api/internal/config"
	"github.com/sunak-tech/CTFbasis/api/internal/db"
	"github.com/sunak-tech/CTFbasis/api/internal/runtime"
)

var (
	ErrRuntimeUnavailable = errors.New("runtime driver unavailable")
	ErrInstanceForbidden  = errors.New("instance belongs to another user")
	ErrChallengeNotReady  = errors.New("challenge is not ready to spawn (missing image/port or unpublished)")
)

type InstanceService struct {
	db     *db.DB
	driver runtime.RuntimeDriver
	cfg    *config.Config
}

func NewInstanceService(database *db.DB, driver runtime.RuntimeDriver, cfg *config.Config) *InstanceService {
	return &InstanceService{db: database, driver: driver, cfg: cfg}
}

// getOwnedInstance はインスタンスを取得し、所有者チェックまで行う共通処理。
// GetInstance / DestroyInstance / RestartInstance から呼ばれる。
func (s *InstanceService) getOwnedInstance(ctx context.Context, instanceID, userID string) (sqlc.Instance, uuid.UUID, error) {
	instanceUUID, err := uuid.Parse(instanceID)
	if err != nil {
		return sqlc.Instance{}, uuid.Nil, fmt.Errorf("parse instance id: %w", err)
	}

	instance, err := s.db.Queries.GetInstance(ctx, instanceUUID)
	if err != nil {
		return sqlc.Instance{}, uuid.Nil, fmt.Errorf("instance not found: %w", err)
	}
	if instance.UserID.String() != userID {
		return sqlc.Instance{}, uuid.Nil, ErrInstanceForbidden
	}

	return instance, instanceUUID, nil
}

// SpawnInstance は指定チャレンジのインスタンスを起動する。
// 既にアクティブなインスタンスがあればそれをそのまま返す。
func (s *InstanceService) SpawnInstance(ctx context.Context, challengeID, userID string) (sqlc.Instance, error) {
	challengeUUID, err := uuid.Parse(challengeID)
	if err != nil {
		return sqlc.Instance{}, fmt.Errorf("parse challenge id: %w", err)
	}
	userUUID, err := uuid.Parse(userID)
	if err != nil {
		return sqlc.Instance{}, fmt.Errorf("parse user id: %w", err)
	}

	existing, err := s.db.Queries.GetActiveInstanceByUserAndChallenge(ctx, sqlc.GetActiveInstanceByUserAndChallengeParams{
		UserID:      userUUID,
		ChallengeID: challengeUUID,
	})
	if err == nil {
		return existing, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return sqlc.Instance{}, fmt.Errorf("check active instance: %w", err)
	}

	if s.driver == nil {
		return sqlc.Instance{}, ErrRuntimeUnavailable
	}

	challenge, err := s.db.Queries.GetChallenge(ctx, challengeUUID)
	if err != nil {
		return sqlc.Instance{}, fmt.Errorf("challenge not found: %w", err)
	}
	if !challenge.Published || !challenge.Image.Valid || !challenge.InternalPort.Valid {
		return sqlc.Instance{}, ErrChallengeNotReady
	}

	ttlSeconds := int(challenge.TtlSeconds)
	if ttlSeconds <= 0 {
		ttlSeconds = s.cfg.DefaultTTLSeconds
	}

	instance, err := s.db.Queries.CreateInstance(ctx, sqlc.CreateInstanceParams{
		ChallengeID: challengeUUID,
		UserID:      userUUID,
		Column3:     sql.NullString{String: fmt.Sprintf("%d", ttlSeconds), Valid: true},
	})
	if err != nil {
		return sqlc.Instance{}, fmt.Errorf("create instance record: %w", err)
	}

	conn, err := s.driver.Spawn(ctx, runtime.SpawnRequest{
		InstanceID:     instance.ID.String(),
		UserID:         userUUID.String(),
		ChallengeID:    challengeUUID.String(),
		ChallengeType:  runtime.ChallengeType(challenge.Type),
		Image:          challenge.Image.String,
		InternalPort:   int(challenge.InternalPort.Int32),
		TTLSeconds:     ttlSeconds,
		ResourceCPU:    challenge.ResourceCpu,
		ResourceMemory: challenge.ResourceMemory,
	})
	if err != nil {
		_, _ = s.db.Queries.UpdateInstancePhase(ctx, sqlc.UpdateInstancePhaseParams{
			ID:    instance.ID,
			Phase: "terminated",
		})
		return sqlc.Instance{}, fmt.Errorf("spawn instance: %w", err)
	}

	updated, err := s.db.Queries.UpdateInstanceConnection(ctx, sqlc.UpdateInstanceConnectionParams{
		ID:       instance.ID,
		ConnType: sql.NullString{String: string(conn.Type), Valid: true},
		ConnUrl:  sql.NullString{String: conn.URL, Valid: conn.URL != ""},
		ConnHost: sql.NullString{String: conn.Host, Valid: conn.Host != ""},
		ConnPort: sql.NullInt32{Int32: int32(conn.Port), Valid: conn.Port != 0},
	})
	if err != nil {
		return sqlc.Instance{}, fmt.Errorf("update instance connection: %w", err)
	}

	return updated, nil
}

func (s *InstanceService) GetInstance(ctx context.Context, instanceID, userID string) (sqlc.Instance, error) {
	instance, _, err := s.getOwnedInstance(ctx, instanceID, userID)
	return instance, err
}

func (s *InstanceService) DestroyInstance(ctx context.Context, instanceID, userID string) error {
	_, instanceUUID, err := s.getOwnedInstance(ctx, instanceID, userID)
	if err != nil {
		return err
	}
	if s.driver == nil {
		return ErrRuntimeUnavailable
	}

	if _, err := s.db.Queries.UpdateInstancePhase(ctx, sqlc.UpdateInstancePhaseParams{
		ID:    instanceUUID,
		Phase: "terminating",
	}); err != nil {
		return fmt.Errorf("update instance phase: %w", err)
	}

	if err := s.driver.Destroy(ctx, instanceUUID.String()); err != nil {
		return fmt.Errorf("destroy instance: %w", err)
	}

	_, err = s.db.Queries.UpdateInstancePhase(ctx, sqlc.UpdateInstancePhaseParams{
		ID:    instanceUUID,
		Phase: "terminated",
	})
	return err
}

func (s *InstanceService) RestartInstance(ctx context.Context, instanceID, userID string) error {
	_, instanceUUID, err := s.getOwnedInstance(ctx, instanceID, userID)
	if err != nil {
		return err
	}
	if s.driver == nil {
		return ErrRuntimeUnavailable
	}

	return s.driver.Restart(ctx, instanceUUID.String())
}