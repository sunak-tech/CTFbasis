package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	sqlc "github.com/sunak-tech/CTFbasis/api/db/sqlc"
	"github.com/sunak-tech/CTFbasis/api/internal/config"
	"github.com/sunak-tech/CTFbasis/api/internal/db"
	"github.com/sunak-tech/CTFbasis/api/internal/runtime"
)

const pgUniqueViolation = "23505"

// allocateTCPPortMaxAttempts はポート割当の競合リトライ回数の上限。
const allocateTCPPortMaxAttempts = 5

var (
	ErrRuntimeUnavailable = errors.New("runtime driver unavailable")
	ErrInstanceForbidden  = errors.New("instance belongs to another user")
	ErrChallengeNotReady  = errors.New("challenge is not ready to spawn (missing image/port or unpublished)")
	ErrNoFreeTCPPort      = errors.New("no free tcp port available in configured range")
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

	challengeType := runtime.ChallengeType(challenge.Type)

	var nodePort int
	var portAllocated bool
	if challengeType == runtime.TypePwn {
		allocated, err := s.allocateTCPPort(ctx, instance.ID)
		if err != nil {
			_, _ = s.db.Queries.UpdateInstancePhase(ctx, sqlc.UpdateInstancePhaseParams{
				ID:    instance.ID,
				Phase: "terminated",
			})
			return sqlc.Instance{}, fmt.Errorf("allocate tcp port: %w", err)
		}
		nodePort = int(allocated)
		portAllocated = true
	}

	conn, err := s.driver.Spawn(ctx, runtime.SpawnRequest{
		InstanceID:     instance.ID.String(),
		UserID:         userUUID.String(),
		ChallengeID:    challengeUUID.String(),
		ChallengeType:  challengeType,
		Image:          challenge.Image.String,
		InternalPort:   int(challenge.InternalPort.Int32),
		TTLSeconds:     ttlSeconds,
		ResourceCPU:    challenge.ResourceCpu,
		ResourceMemory: challenge.ResourceMemory,
		NodePort:       nodePort,
	})
	if err != nil {
		if portAllocated {
			_ = s.db.Queries.ReleasePort(ctx, instance.ID)
		}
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
	instance, instanceUUID, err := s.getOwnedInstance(ctx, instanceID, userID)
	if err != nil {
		return err
	}
	if s.driver == nil {
		return ErrRuntimeUnavailable
	}

	challenge, err := s.db.Queries.GetChallenge(ctx, instance.ChallengeID)
	if err != nil {
		return fmt.Errorf("challenge not found: %w", err)
	}

	if _, err := s.db.Queries.UpdateInstancePhase(ctx, sqlc.UpdateInstancePhaseParams{
		ID:    instanceUUID,
		Phase: "terminating",
	}); err != nil {
		return fmt.Errorf("update instance phase: %w", err)
	}

	ref := runtime.InstanceRef{
		InstanceID:    instanceUUID.String(),
		ChallengeID:   instance.ChallengeID.String(),
		UserID:        instance.UserID.String(),
		ChallengeType: runtime.ChallengeType(challenge.Type),
	}
	if err := s.driver.Destroy(ctx, ref); err != nil {
		return fmt.Errorf("destroy instance: %w", err)
	}

	// pwn 等で割り当てたポートを解放する。対象行が無い場合は no-op。
	if err := s.db.Queries.ReleasePort(ctx, instanceUUID); err != nil {
		return fmt.Errorf("release tcp port: %w", err)
	}

	_, err = s.db.Queries.UpdateInstancePhase(ctx, sqlc.UpdateInstancePhaseParams{
		ID:    instanceUUID,
		Phase: "terminated",
	})
	return err
}

func (s *InstanceService) RestartInstance(ctx context.Context, instanceID, userID string) error {
	instance, instanceUUID, err := s.getOwnedInstance(ctx, instanceID, userID)
	if err != nil {
		return err
	}
	if s.driver == nil {
		return ErrRuntimeUnavailable
	}

	challenge, err := s.db.Queries.GetChallenge(ctx, instance.ChallengeID)
	if err != nil {
		return fmt.Errorf("challenge not found: %w", err)
	}

	return s.driver.Restart(ctx, runtime.InstanceRef{
		InstanceID:    instanceUUID.String(),
		ChallengeID:   instance.ChallengeID.String(),
		UserID:        instance.UserID.String(),
		ChallengeType: runtime.ChallengeType(challenge.Type),
	})
}

// allocateTCPPort は config.TCPPortRangeStart〜TCPPortRangeEnd の範囲内で
// 未使用のポートを選び、tcp_port_allocations に確保する。同時リクエストと
// 競合した場合（UNIQUE制約違反）は候補を選び直して数回リトライする。
func (s *InstanceService) allocateTCPPort(ctx context.Context, instanceID uuid.UUID) (int32, error) {
	for attempt := 0; attempt < allocateTCPPortMaxAttempts; attempt++ {
		used, err := s.db.Queries.ListAllocatedPorts(ctx)
		if err != nil {
			return 0, fmt.Errorf("list allocated ports: %w", err)
		}
		usedSet := make(map[int32]struct{}, len(used))
		for _, p := range used {
			usedSet[p] = struct{}{}
		}

		var candidate int32 = -1
		for port := s.cfg.TCPPortRangeStart; port <= s.cfg.TCPPortRangeEnd; port++ {
			if _, taken := usedSet[int32(port)]; !taken {
				candidate = int32(port)
				break
			}
		}
		if candidate == -1 {
			return 0, ErrNoFreeTCPPort
		}

		allocated, err := s.db.Queries.AllocateTCPPort(ctx, sqlc.AllocateTCPPortParams{
			InstanceID: instanceID,
			Port:       candidate,
		})
		if err == nil {
			return allocated.Port, nil
		}

		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == pgUniqueViolation {
			continue // 競合。次の試行で選び直す。
		}
		return 0, fmt.Errorf("allocate tcp port: %w", err)
	}

	return 0, ErrNoFreeTCPPort
}