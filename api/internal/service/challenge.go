package service

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"

	"github.com/google/uuid"
	sqlc "github.com/sunak-tech/CTFbasis/api/db/sqlc"
	"github.com/sunak-tech/CTFbasis/api/internal/config"
	"github.com/sunak-tech/CTFbasis/api/internal/db"
	"github.com/sunak-tech/CTFbasis/api/internal/runtime"
	"k8s.io/apimachinery/pkg/api/resource"
)

type CreateChallengeRequest struct {
	Title        string `json:"title"`
	Description  string `json:"description"`
	Category     string `json:"category"`
	Difficulty   string `json:"difficulty"`
	Type         string `json:"type"`
	RuntimeClass string `json:"runtime_class"`
}

type UpdateChallengeRequest struct {
	Title          string  `json:"title"`
	ResourceCPU    string  `json:"resource_cpu"`
	ResourceMemory string  `json:"resource_memory"`
	TTLSeconds     int32   `json:"ttl_seconds"`
	RuntimeClass   *string `json:"runtime_class"`
}

type ChallengeService struct {
	db              *db.DB
	driver          runtime.RuntimeDriver
	cfg             *config.Config
	instanceService *InstanceService
	imagePusher     ImagePusher
	imagePusherErr  error
}

var (
	ErrChallengeNotFound           = errors.New("challenge not found")
	ErrChallengeForbidden          = errors.New("challenge belongs to another author")
	ErrChallengeImageNotConfigured = errors.New("challenge image is not configured")
	ErrChallengeCleanupFailed      = errors.New("failed to clean up challenge instances before deletion")
	ErrInvalidChallengeInput       = errors.New("invalid challenge input")
)

const (
	maxChallengeCPUMillis    = 4000                // 4 cores
	maxChallengeMemoryBytes  = 4 * 1024 * 1024 * 1024 // 4 GiB
	maxChallengeTTLSeconds   = 86400               // 24 hours
)

// NewChallengeService は is（InstanceService）を受け取り、DeleteChallenge が
// 稼働中インスタンスの破棄に既存の instanceService.destroyInstance を再利用
// できるようにする（同じ package service 内なので非公開メソッドを直接呼べる）。
func NewChallengeService(database *db.DB, driver runtime.RuntimeDriver, cfg *config.Config, is *InstanceService) *ChallengeService {
	var pusher ImagePusher
	var pusherErr error
	if cfg != nil && strings.TrimSpace(cfg.RegistryURL) != "" {
		pusher, pusherErr = NewOCIRegistryPusher(RegistryPusherConfig{
			RegistryURL: cfg.RegistryURL,
			CACertFile:  cfg.RegistryCACertFile,
			Username:    cfg.RegistryPushUsername,
			Password:    cfg.RegistryPushPassword,
			Insecure:    cfg.RegistryInsecure,
		})
		if pusherErr != nil {
			slog.Warn("failed to initialize OCI registry pusher", "err", pusherErr)
		}
	}

	return &ChallengeService{
		db:              database,
		driver:          driver,
		cfg:             cfg,
		instanceService: is,
		imagePusher:     pusher,
		imagePusherErr:  pusherErr,
	}
}

// SetImagePusher はテスト等で ImagePusher 実装を差し替えるために使う。
func (s *ChallengeService) SetImagePusher(p ImagePusher) {
	s.imagePusher = p
	s.imagePusherErr = nil
}

func isValidChallengeType(t string) bool {
	switch runtime.ChallengeType(t) {
	case runtime.TypeWebShared,
		runtime.TypeWebPrivate,
		runtime.TypePwn,
		runtime.TypeSSH,
		runtime.TypeBoot2Root:
		return true
	default:
		return false
	}
}

func isValidDifficulty(d string) bool {
	switch d {
	case "easy", "medium", "hard", "insane":
		return true
	default:
		return false
	}
}

func isValidRuntimeClass(rc string) bool {
	switch rc {
	case "", "gvisor", "runc", "kata":
		return true
	default:
		return false
	}
}

// authorizeChallengeOwner は challenge を取得し、作者本人または admin ロール
// でなければ ErrChallengeForbidden を返す。取得済みの challenge も返すため、
// 呼び出し側で GetChallenge を二重に呼ぶ必要はない。
func (s *ChallengeService) authorizeChallengeOwner(ctx context.Context, challengeUUID uuid.UUID, userID, role string) (sqlc.Challenge, error) {
	challenge, err := s.db.Queries.GetChallenge(ctx, challengeUUID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return sqlc.Challenge{}, ErrChallengeNotFound
		}
		return sqlc.Challenge{}, fmt.Errorf("get challenge: %w", err)
	}
	if challenge.AuthorID.String() != userID && role != "admin" {
		return sqlc.Challenge{}, ErrChallengeForbidden
	}
	return challenge, nil
}

func validateChallengeResourceCPU(raw string) error {
	q, err := resource.ParseQuantity(raw)
	if err != nil {
		return fmt.Errorf("%w: invalid resource_cpu %q", ErrInvalidChallengeInput, raw)
	}
	if q.MilliValue() <= 0 || q.MilliValue() > maxChallengeCPUMillis {
		return fmt.Errorf("%w: resource_cpu must be > 0 and <= 4", ErrInvalidChallengeInput)
	}
	return nil
}

func validateChallengeResourceMemory(raw string) error {
	q, err := resource.ParseQuantity(raw)
	if err != nil {
		return fmt.Errorf("%w: invalid resource_memory %q", ErrInvalidChallengeInput, raw)
	}
	if q.Value() <= 0 || q.Value() > maxChallengeMemoryBytes {
		return fmt.Errorf("%w: resource_memory must be > 0 and <= 4Gi", ErrInvalidChallengeInput)
	}
	return nil
}

func (s *ChallengeService) CreateChallenge(ctx context.Context, userID string, req CreateChallengeRequest) (sqlc.Challenge, error) {
	authorID, err := uuid.Parse(userID)
	if err != nil {
		return sqlc.Challenge{}, fmt.Errorf("parse user id: %w", err)
	}

	if strings.TrimSpace(req.Title) == "" {
		return sqlc.Challenge{}, fmt.Errorf("%w: title is required", ErrInvalidChallengeInput)
	}
	if !isValidChallengeType(req.Type) {
		return sqlc.Challenge{}, fmt.Errorf("%w: invalid type %q", ErrInvalidChallengeInput, req.Type)
	}

	difficulty := req.Difficulty
	if difficulty == "" {
		difficulty = "medium"
	}
	if !isValidDifficulty(difficulty) {
		return sqlc.Challenge{}, fmt.Errorf("%w: invalid difficulty %q", ErrInvalidChallengeInput, difficulty)
	}
	if !isValidRuntimeClass(req.RuntimeClass) {
		return sqlc.Challenge{}, fmt.Errorf("%w: invalid runtime_class %q", ErrInvalidChallengeInput, req.RuntimeClass)
	}

	return s.db.Queries.CreateChallenge(ctx, sqlc.CreateChallengeParams{
		Title:        req.Title,
		Description:  req.Description,
		Category:     req.Category,
		Difficulty:   difficulty,
		AuthorID:     authorID,
		Type:         req.Type,
		RuntimeClass: req.RuntimeClass,
	})
}

func (s *ChallengeService) UpdateChallenge(ctx context.Context, challengeID string, userID string, role string, req UpdateChallengeRequest) (sqlc.Challenge, error) {
	if req.RuntimeClass != nil && !isValidRuntimeClass(*req.RuntimeClass) {
		return sqlc.Challenge{}, fmt.Errorf("%w: invalid runtime_class %q", ErrInvalidChallengeInput, *req.RuntimeClass)
	}
	if req.ResourceCPU != "" {
		if err := validateChallengeResourceCPU(req.ResourceCPU); err != nil {
			return sqlc.Challenge{}, err
		}
	}
	if req.ResourceMemory != "" {
		if err := validateChallengeResourceMemory(req.ResourceMemory); err != nil {
			return sqlc.Challenge{}, err
		}
	}
	if req.TTLSeconds < 0 || req.TTLSeconds > maxChallengeTTLSeconds {
		return sqlc.Challenge{}, fmt.Errorf("%w: ttl_seconds must be between 0 and %d", ErrInvalidChallengeInput, maxChallengeTTLSeconds)
	}

	challengeUUID, err := uuid.Parse(challengeID)
	if err != nil {
		return sqlc.Challenge{}, fmt.Errorf("%w: invalid challenge id", ErrInvalidChallengeInput)
	}

	// 現在の値を取得（+所有者チェック）して、空フィールドはそのまま維持する
	current, err := s.authorizeChallengeOwner(ctx, challengeUUID, userID, role)
	if err != nil {
		return sqlc.Challenge{}, err
	}

	title := current.Title
	if req.Title != "" {
		title = req.Title
	}
	cpu := current.ResourceCpu
	if req.ResourceCPU != "" {
		cpu = req.ResourceCPU
	}
	memory := current.ResourceMemory
	if req.ResourceMemory != "" {
		memory = req.ResourceMemory
	}
	ttl := current.TtlSeconds
	if req.TTLSeconds > 0 {
		ttl = req.TTLSeconds
	}
	runtimeClass := current.RuntimeClass
	if req.RuntimeClass != nil {
		runtimeClass = *req.RuntimeClass
	}

	return s.db.Queries.UpdateChallengeMetadata(ctx, sqlc.UpdateChallengeMetadataParams{
		ID:             challengeUUID,
		Title:          title,
		ResourceCpu:    cpu,
		ResourceMemory: memory,
		TtlSeconds:     ttl,
		RuntimeClass:   runtimeClass,
	})
}

// DeleteChallenge は所有者チェック後、紐づく instances を先に破棄・削除して
// から challenge 本体を削除する。instances.challenge_id は ON DELETE
// RESTRICT なので、行が1つでも残っていると DELETE は拒否される。
// destroyInstance は phase を更新するだけで行自体は消さないため、
// k8s/ポートの後始末が終わった後で明示的に instances 行を DELETE する
// （ssh_credentials/tcp_port_allocations は instance_id に ON DELETE
// CASCADE があるため、instances 行を消せば芋づる式に片付く）。
func (s *ChallengeService) DeleteChallenge(ctx context.Context, challengeID string, userID string, role string) error {
	challengeUUID, err := uuid.Parse(challengeID)
	if err != nil {
		return fmt.Errorf("%w: invalid challenge id", ErrInvalidChallengeInput)
	}
	challenge, err := s.authorizeChallengeOwner(ctx, challengeUUID, userID, role)
	if err != nil {
		return err
	}

	if challenge.Type == string(runtime.TypeWebShared) {
		if s.driver == nil {
			return ErrRuntimeUnavailable
		}
		if err := s.driver.Destroy(ctx, runtime.InstanceRef{
			InstanceID:    challenge.ID.String(),
			ChallengeID:   challenge.ID.String(),
			ChallengeType: runtime.TypeWebShared,
		}); err != nil {
			return fmt.Errorf("%w: web_shared %s: %v", ErrChallengeCleanupFailed, challenge.ID, err)
		}
	}

	instances, err := s.db.Queries.ListInstancesByChallenge(ctx, challengeUUID)
	if err != nil {
		return fmt.Errorf("list challenge instances: %w", err)
	}

	for _, instance := range instances {
		if instance.Phase == "terminated" {
			continue // 既に片付き済み。行の削除だけ後段でまとめて行う。
		}
		if err := s.instanceService.destroyInstance(ctx, instance); err != nil {
			return fmt.Errorf("%w: instance %s: %v", ErrChallengeCleanupFailed, instance.ID, err)
		}
	}

	if len(instances) > 0 {
		if err := s.db.Queries.DeleteInstancesByChallenge(ctx, challengeUUID); err != nil {
			return fmt.Errorf("%w: delete instance rows: %v", ErrChallengeCleanupFailed, err)
		}
	}

	return s.db.Queries.DeleteChallenge(ctx, challengeUUID)
}

func (s *ChallengeService) UploadArtifact(ctx context.Context, challengeID string, userID string, role string, tarballReader io.Reader, internalPort int) (sqlc.Challenge, error) {
	// tempディレクトリを明示指定(環境変数依存を避ける)
	tempDir := os.Getenv("ARTIFACT_TMP_DIR")
	if tempDir == "" {
		tempDir = os.TempDir()
	}

	tempFile, err := os.CreateTemp(tempDir, "challenge-artifact-*.tar")
	if err != nil {
		return sqlc.Challenge{}, fmt.Errorf("create temp file: %w", err)
	}
	tempPath := tempFile.Name()
	defer func() {
		_ = os.Remove(tempPath)
	}()

	hash := sha256.New()
	if _, err := io.Copy(io.MultiWriter(tempFile, hash), tarballReader); err != nil {
		_ = tempFile.Close()
		return sqlc.Challenge{}, fmt.Errorf("store artifact: %w", err)
	}

	if err := tempFile.Close(); err != nil {
		return sqlc.Challenge{}, fmt.Errorf("close temp file: %w", err)
	}

	composeHash := hex.EncodeToString(hash.Sum(nil))
	return s.UploadArtifactFromFile(ctx, challengeID, userID, role, tempPath, composeHash, internalPort)
}

// UploadArtifactFromFile は既に単一の一時ファイルへストリーミング済みの tar と
// SHA-256 ハッシュを受け取り、レジストリ Push と DB 更新（＋公開中 web_shared の
// 自動ローリング更新）を行う。
func (s *ChallengeService) UploadArtifactFromFile(ctx context.Context, challengeID string, userID string, role string, tempPath string, composeHash string, internalPort int) (sqlc.Challenge, error) {
	if internalPort < 1 || internalPort > 65535 {
		return sqlc.Challenge{}, fmt.Errorf("%w: internal_port must be between 1 and 65535", ErrInvalidChallengeInput)
	}

	challengeUUID, err := uuid.Parse(challengeID)
	if err != nil {
		return sqlc.Challenge{}, fmt.Errorf("%w: invalid challenge id", ErrInvalidChallengeInput)
	}
	if _, err := s.authorizeChallengeOwner(ctx, challengeUUID, userID, role); err != nil {
		return sqlc.Challenge{}, err
	}

	if s.imagePusher == nil {
		if s.imagePusherErr != nil {
			return sqlc.Challenge{}, fmt.Errorf("registry pusher unavailable: %w", s.imagePusherErr)
		}
		return sqlc.Challenge{}, errors.New("registry pusher unavailable")
	}

	targetRef, err := s.imagePusher.PushTarball(ctx, tempPath, challengeUUID.String(), composeHash[:12])
	if err != nil {
		return sqlc.Challenge{}, fmt.Errorf("push artifact image: %w", err)
	}

	updated, err := s.db.Queries.UpdateChallengeArtifact(ctx, sqlc.UpdateChallengeArtifactParams{
		ID:           challengeUUID,
		Image:        sql.NullString{String: targetRef, Valid: true},
		InternalPort: sql.NullInt32{Int32: int32(internalPort), Valid: true},
		ComposeHash:  sql.NullString{String: composeHash, Valid: true},
	})
	if err != nil {
		return sqlc.Challenge{}, err
	}

	if err := s.reconcilePublishedWebShared(ctx, updated); err != nil {
		return sqlc.Challenge{}, fmt.Errorf("reconcile published web_shared: %w", err)
	}

	return updated, nil
}

// reconcilePublishedWebShared は既に公開中の web_shared 問題に対して
// Artifact（イメージ / internal_port）が更新されたとき、稼働中の Deployment /
// Service / NetworkPolicy を新しい設定で自動ローリング更新する。
func (s *ChallengeService) reconcilePublishedWebShared(ctx context.Context, ch sqlc.Challenge) error {
	if !ch.Published || ch.Type != string(runtime.TypeWebShared) {
		return nil
	}
	if !ch.Image.Valid || !ch.InternalPort.Valid {
		return ErrChallengeImageNotConfigured
	}
	if s.driver == nil {
		return ErrRuntimeUnavailable
	}

	ttlSeconds := int(ch.TtlSeconds)
	if ttlSeconds <= 0 && s.cfg != nil {
		ttlSeconds = s.cfg.DefaultTTLSeconds
	}

	_, err := s.driver.Spawn(ctx, runtime.SpawnRequest{
		InstanceID:     ch.ID.String(),
		ChallengeID:    ch.ID.String(),
		ChallengeType:  runtime.TypeWebShared,
		Image:          ch.Image.String,
		InternalPort:   int(ch.InternalPort.Int32),
		TTLSeconds:     ttlSeconds,
		ResourceCPU:    ch.ResourceCpu,
		ResourceMemory: ch.ResourceMemory,
		RuntimeClass:   ch.RuntimeClass,
	})
	return err
}

func (s *ChallengeService) PublishChallenge(ctx context.Context, challengeID string, userID string, role string) (sqlc.Challenge, error) {
	challengeUUID, err := uuid.Parse(challengeID)
	if err != nil {
		return sqlc.Challenge{}, fmt.Errorf("%w: invalid challenge id", ErrInvalidChallengeInput)
	}
	current, err := s.authorizeChallengeOwner(ctx, challengeUUID, userID, role)
	if err != nil {
		return sqlc.Challenge{}, err
	}

	spawnedWebShared := false
	if current.Type == string(runtime.TypeWebShared) {
		if !current.Image.Valid || !current.InternalPort.Valid {
			return sqlc.Challenge{}, ErrChallengeImageNotConfigured
		}
		if s.driver == nil {
			return sqlc.Challenge{}, ErrRuntimeUnavailable
		}

		ttlSeconds := int(current.TtlSeconds)
		if ttlSeconds <= 0 && s.cfg != nil {
			ttlSeconds = s.cfg.DefaultTTLSeconds
		}

		_, err = s.driver.Spawn(ctx, runtime.SpawnRequest{
			InstanceID:     current.ID.String(),
			ChallengeID:    current.ID.String(),
			ChallengeType:  runtime.TypeWebShared,
			Image:          current.Image.String,
			InternalPort:   int(current.InternalPort.Int32),
			TTLSeconds:     ttlSeconds,
			ResourceCPU:    current.ResourceCpu,
			ResourceMemory: current.ResourceMemory,
			RuntimeClass:   current.RuntimeClass,
		})
		if err != nil {
			return sqlc.Challenge{}, err
		}
		spawnedWebShared = true
	}

	challenge, err := s.db.Queries.PublishChallenge(ctx, challengeUUID)
	if err != nil {
		if spawnedWebShared {
			if destroyErr := s.driver.Destroy(context.WithoutCancel(ctx), runtime.InstanceRef{
				InstanceID:    current.ID.String(),
				ChallengeID:   current.ID.String(),
				ChallengeType: runtime.TypeWebShared,
			}); destroyErr != nil {
				slog.Warn("PublishChallenge: rollback destroy web_shared failed", "challenge_id", current.ID, "err", destroyErr)
			}
		}
		return sqlc.Challenge{}, err
	}

	return challenge, nil
}

// UnpublishChallenge は PublishChallenge の逆操作。published を false に戻し、
// web_shared の場合は Publish 時に起動した共有デプロイを片付ける
// (instances テーブルに行を持たない共有デプロイのため destroyInstance ではなく
// driver.Destroy を直接呼ぶ。既に存在しない場合もベストエフォートで無視する)。
func (s *ChallengeService) UnpublishChallenge(ctx context.Context, challengeID string, userID string, role string) (sqlc.Challenge, error) {
	challengeUUID, err := uuid.Parse(challengeID)
	if err != nil {
		return sqlc.Challenge{}, fmt.Errorf("%w: invalid challenge id", ErrInvalidChallengeInput)
	}
	current, err := s.authorizeChallengeOwner(ctx, challengeUUID, userID, role)
	if err != nil {
		return sqlc.Challenge{}, err
	}

	challenge, err := s.db.Queries.UnpublishChallenge(ctx, challengeUUID)
	if err != nil {
		return sqlc.Challenge{}, err
	}

	if current.Type == string(runtime.TypeWebShared) && s.driver != nil {
		_ = s.driver.Destroy(ctx, runtime.InstanceRef{
			InstanceID:    challenge.ID.String(),
			ChallengeID:   challenge.ID.String(),
			ChallengeType: runtime.TypeWebShared,
		})
	}

	return challenge, nil
}
