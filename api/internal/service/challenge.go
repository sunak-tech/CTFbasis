package service

import (
	"archive/tar"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"database/sql"

	"github.com/docker/docker/api/types/image"
	"github.com/docker/docker/client"
	"github.com/google/uuid"
	sqlc "github.com/sunak-tech/CTFbasis/api/db/sqlc"
	"github.com/sunak-tech/CTFbasis/api/internal/config"
	"github.com/sunak-tech/CTFbasis/api/internal/db"
	"github.com/sunak-tech/CTFbasis/api/internal/runtime"
)

type CreateChallengeRequest struct {
	Title       string `json:"title"`
	Description string `json:"description"`
	Category    string `json:"category"`
	Difficulty  string `json:"difficulty"`
	Type        string `json:"type"`
}

type UpdateChallengeRequest struct {
	Title          string `json:"title"`
	ResourceCPU    string `json:"resource_cpu"`
	ResourceMemory string `json:"resource_memory"`
	TTLSeconds     int32  `json:"ttl_seconds"`
}

type ChallengeService struct {
	db              *db.DB
	driver          runtime.RuntimeDriver
	cfg             *config.Config
	instanceService *InstanceService
}

var (
	ErrChallengeForbidden          = errors.New("challenge belongs to another author")
	ErrChallengeImageNotConfigured = errors.New("challenge image is not configured")
	ErrChallengeCleanupFailed      = errors.New("failed to clean up challenge instances before deletion")
)

// NewChallengeService は is（InstanceService）を受け取り、DeleteChallenge が
// 稼働中インスタンスの破棄に既存の instanceService.destroyInstance を再利用
// できるようにする（同じ package service 内なので非公開メソッドを直接呼べる）。
func NewChallengeService(database *db.DB, driver runtime.RuntimeDriver, cfg *config.Config, is *InstanceService) *ChallengeService {
	return &ChallengeService{db: database, driver: driver, cfg: cfg, instanceService: is}
}

// authorizeChallengeOwner は challenge を取得し、作者本人または admin ロール
// でなければ ErrChallengeForbidden を返す。取得済みの challenge も返すため、
// 呼び出し側で GetChallenge を二重に呼ぶ必要はない。
func (s *ChallengeService) authorizeChallengeOwner(ctx context.Context, challengeUUID uuid.UUID, userID, role string) (sqlc.Challenge, error) {
	challenge, err := s.db.Queries.GetChallenge(ctx, challengeUUID)
	if err != nil {
		return sqlc.Challenge{}, fmt.Errorf("challenge not found: %w", err)
	}
	if challenge.AuthorID.String() != userID && role != "admin" {
		return sqlc.Challenge{}, ErrChallengeForbidden
	}
	return challenge, nil
}

func (s *ChallengeService) CreateChallenge(ctx context.Context, userID string, req CreateChallengeRequest) (sqlc.Challenge, error) {
	authorID, err := uuid.Parse(userID)
	if err != nil {
		return sqlc.Challenge{}, fmt.Errorf("parse user id: %w", err)
	}

	return s.db.Queries.CreateChallenge(ctx, sqlc.CreateChallengeParams{
		Title:       req.Title,
		Description: req.Description,
		Category:    req.Category,
		Difficulty:  req.Difficulty,
		AuthorID:    authorID,
		Type:        req.Type,
	})
}

func (s *ChallengeService) UpdateChallenge(ctx context.Context, challengeID string, userID string, role string, req UpdateChallengeRequest) (sqlc.Challenge, error) {
	challengeUUID, err := uuid.Parse(challengeID)
	if err != nil {
		return sqlc.Challenge{}, fmt.Errorf("parse challenge id: %w", err)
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

	return s.db.Queries.UpdateChallengeMetadata(ctx, sqlc.UpdateChallengeMetadataParams{
		ID:             challengeUUID,
		Title:          title,
		ResourceCpu:    cpu,
		ResourceMemory: memory,
		TtlSeconds:     ttl,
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
		return fmt.Errorf("parse challenge id: %w", err)
	}
	if _, err := s.authorizeChallengeOwner(ctx, challengeUUID, userID, role); err != nil {
		return err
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

func (s *ChallengeService) UploadArtifact(ctx context.Context, challengeID string, userID string, role string, tarball io.Reader, internalPort int) (sqlc.Challenge, error) {
	challengeUUID, err := uuid.Parse(challengeID)
	if err != nil {
		return sqlc.Challenge{}, fmt.Errorf("parse challenge id: %w", err)
	}
	if _, err := s.authorizeChallengeOwner(ctx, challengeUUID, userID, role); err != nil {
		return sqlc.Challenge{}, err
	}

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
	if _, err := io.Copy(io.MultiWriter(tempFile, hash), tarball); err != nil {
		tempFile.Close()
		return sqlc.Challenge{}, fmt.Errorf("store artifact: %w", err)
	}

	// Close前にstatで存在と書き込み完了を確認（切り分け用ログ）
	if fi, statErr := tempFile.Stat(); statErr == nil {
		slog.Info("artifact temp file written", "path", tempPath, "size", fi.Size())
	}

	if err := tempFile.Close(); err != nil {
		return sqlc.Challenge{}, fmt.Errorf("close temp file: %w", err)
	}

	// Close直後に存在確認（ここで消えていればtmpクリーンアップ/別Podが確定原因）
	if _, statErr := os.Stat(tempPath); statErr != nil {
		return sqlc.Challenge{}, fmt.Errorf("temp file missing right after close: %w", statErr)
	}

	composeHash := hex.EncodeToString(hash.Sum(nil))
	sourceRef, err := readSourceReferenceFromDockerSave(tempPath)
	if err != nil {
		return sqlc.Challenge{}, fmt.Errorf("read source ref: %w", err)
	}

	cli, err := client.NewClientWithOpts(client.FromEnv, client.WithAPIVersionNegotiation())
	if err != nil {
		return sqlc.Challenge{}, fmt.Errorf("docker client: %w", err)
	}

	loadFile, err := os.Open(tempPath)
	if err != nil {
		return sqlc.Challenge{}, fmt.Errorf("reopen temp file for load: %w", err)
	}
	loadResp, err := cli.ImageLoad(ctx, loadFile, true)
	loadFile.Close()
	if err != nil {
		return sqlc.Challenge{}, fmt.Errorf("image load: %w", err)
	}
	if _, err := io.Copy(io.Discard, loadResp.Body); err != nil {
		_ = loadResp.Body.Close()
		return sqlc.Challenge{}, fmt.Errorf("drain image load response: %w", err)
	}
	if err := loadResp.Body.Close(); err != nil {
		return sqlc.Challenge{}, fmt.Errorf("close image load response: %w", err)
	}

	targetRef := challengeImageReference(s.cfg.RegistryURL, challengeUUID.String())
	if err := cli.ImageTag(ctx, sourceRef, targetRef); err != nil {
		return sqlc.Challenge{}, fmt.Errorf("image tag: %w", err)
	}

	pushBody, err := cli.ImagePush(ctx, targetRef, image.PushOptions{})
	if err != nil {
		return sqlc.Challenge{}, fmt.Errorf("image push: %w", err)
	}
	if _, err := io.Copy(io.Discard, pushBody); err != nil {
		_ = pushBody.Close()
		return sqlc.Challenge{}, fmt.Errorf("drain image push response: %w", err)
	}
	if err := pushBody.Close(); err != nil {
		return sqlc.Challenge{}, fmt.Errorf("close image push response: %w", err)
	}

	return s.db.Queries.UpdateChallengeArtifact(ctx, sqlc.UpdateChallengeArtifactParams{
		ID:           challengeUUID,
		Image:        sql.NullString{String: targetRef, Valid: true},
		InternalPort: sql.NullInt32{Int32: int32(internalPort), Valid: true},
		ComposeHash:  sql.NullString{String: composeHash, Valid: true},
	})
}

func (s *ChallengeService) PublishChallenge(ctx context.Context, challengeID string, userID string, role string) (sqlc.Challenge, error) {
	challengeUUID, err := uuid.Parse(challengeID)
	if err != nil {
		return sqlc.Challenge{}, fmt.Errorf("parse challenge id: %w", err)
	}
	if _, err := s.authorizeChallengeOwner(ctx, challengeUUID, userID, role); err != nil {
		return sqlc.Challenge{}, err
	}

	challenge, err := s.db.Queries.PublishChallenge(ctx, challengeUUID)
	if err != nil {
		return sqlc.Challenge{}, err
	}

	if challenge.Type == string(runtime.TypeWebShared) {
		if !challenge.Image.Valid || !challenge.InternalPort.Valid {
			return sqlc.Challenge{}, ErrChallengeImageNotConfigured
		}

		ttlSeconds := int(challenge.TtlSeconds)
		if ttlSeconds <= 0 {
			ttlSeconds = s.cfg.DefaultTTLSeconds
		}

		_, err = s.driver.Spawn(ctx, runtime.SpawnRequest{
			InstanceID:     challenge.ID.String(),
			ChallengeID:    challenge.ID.String(),
			ChallengeType:  runtime.TypeWebShared,
			Image:          challenge.Image.String,
			InternalPort:   int(challenge.InternalPort.Int32),
			TTLSeconds:     ttlSeconds,
			ResourceCPU:    challenge.ResourceCpu,
			ResourceMemory: challenge.ResourceMemory,
		})
		if err != nil {
			return sqlc.Challenge{}, err
		}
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
		return sqlc.Challenge{}, fmt.Errorf("parse challenge id: %w", err)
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

type dockerManifestEntry struct {
	Config   string   `json:"Config"`
	RepoTags []string `json:"RepoTags"`
	Layers   []string `json:"Layers"`
}

func readSourceReferenceFromDockerSave(path string) (string, error) {
	file, err := os.Open(filepath.Clean(path))
	if err != nil {
		return "", err
	}
	defer file.Close()

	reader := tar.NewReader(file)
	for {
		hdr, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
		if hdr.Name != "manifest.json" {
			continue
		}

		var manifest []dockerManifestEntry
		if err := json.NewDecoder(reader).Decode(&manifest); err != nil {
			return "", err
		}
		if len(manifest) == 0 || len(manifest[0].RepoTags) == 0 || manifest[0].RepoTags[0] == "" {
			return "", errors.New("docker save archive does not contain a repository tag")
		}
		return manifest[0].RepoTags[0], nil
	}

	return "", errors.New("manifest.json not found in docker save archive")
}

func challengeImageReference(registryURL, challengeID string) string {
	return fmt.Sprintf("%s/%s:latest", strings.TrimSuffix(registryURL, "/"), challengeID)
}
