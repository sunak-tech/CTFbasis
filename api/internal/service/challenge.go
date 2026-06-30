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
	"os"
	"path/filepath"
	"strings"

	"database/sql"

	"github.com/docker/docker/api/types/image"
	"github.com/docker/docker/client"
	"github.com/google/uuid"
	sqlc "github.com/sunak-tech/CTFbasis/api/db/sqlc" //パッケージ名がsqlchgenだったのでエイリアスをsqlcにして対応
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

type ChallengeService struct {
	db     *db.DB
	driver runtime.RuntimeDriver
	cfg    *config.Config
}

func NewChallengeService(database *db.DB, driver runtime.RuntimeDriver, cfg *config.Config) *ChallengeService {
	return &ChallengeService{db: database, driver: driver, cfg: cfg}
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

func (s *ChallengeService) UploadArtifact(ctx context.Context, challengeID string, userID string, tarball io.Reader, internalPort int) (sqlc.Challenge, error) {
	_ = userID

	challengeUUID, err := uuid.Parse(challengeID)
	if err != nil {
		return sqlc.Challenge{}, fmt.Errorf("parse challenge id: %w", err)
	}

	tempFile, err := os.CreateTemp("", "challenge-artifact-*.tar")
	if err != nil {
		return sqlc.Challenge{}, err
	}
	tempPath := tempFile.Name()
	defer func() {
		_ = tempFile.Close()
		_ = os.Remove(tempPath)
	}()

	hash := sha256.New()
	if _, err := io.Copy(io.MultiWriter(tempFile, hash), tarball); err != nil {
		return sqlc.Challenge{}, fmt.Errorf("store artifact: %w", err)
	}
	if err := tempFile.Close(); err != nil {
		return sqlc.Challenge{}, err
	}

	composeHash := hex.EncodeToString(hash.Sum(nil))
	sourceRef, err := readSourceReferenceFromDockerSave(tempPath)
	if err != nil {
		return sqlc.Challenge{}, err
	}

	cli, err := client.NewClientWithOpts(client.FromEnv, client.WithAPIVersionNegotiation())
	if err != nil {
		return sqlc.Challenge{}, err
	}

	loadFile, err := os.Open(tempPath)
	if err != nil {
		return sqlc.Challenge{}, err
	}
	loadResp, err := cli.ImageLoad(ctx, loadFile, true)
	loadFile.Close()
	if err != nil {
		return sqlc.Challenge{}, err
	}
	if _, err := io.Copy(io.Discard, loadResp.Body); err != nil {
		_ = loadResp.Body.Close()
		return sqlc.Challenge{}, err
	}
	if err := loadResp.Body.Close(); err != nil {
		return sqlc.Challenge{}, err
	}

	targetRef := challengeImageReference(s.cfg.RegistryURL, challengeUUID.String())
	if err := cli.ImageTag(ctx, sourceRef, targetRef); err != nil {
		return sqlc.Challenge{}, err
	}

	pushBody, err := cli.ImagePush(ctx, targetRef, image.PushOptions{})
	if err != nil {
		return sqlc.Challenge{}, err
	}
	if _, err := io.Copy(io.Discard, pushBody); err != nil {
		_ = pushBody.Close()
		return sqlc.Challenge{}, err
	}
	if err := pushBody.Close(); err != nil {
		return sqlc.Challenge{}, err
	}

	return s.db.Queries.UpdateChallengeArtifact(ctx, sqlc.UpdateChallengeArtifactParams{
		ID:           challengeUUID,
		Image:        sql.NullString{String: targetRef, Valid: true},
		InternalPort: sql.NullInt32{Int32: int32(internalPort), Valid: true},
		ComposeHash:  sql.NullString{String: composeHash, Valid: true},
	})
}

func (s *ChallengeService) PublishChallenge(ctx context.Context, challengeID string, userID string) (sqlc.Challenge, error) {
	_ = userID

	challengeUUID, err := uuid.Parse(challengeID)
	if err != nil {
		return sqlc.Challenge{}, fmt.Errorf("parse challenge id: %w", err)
	}

	challenge, err := s.db.Queries.PublishChallenge(ctx, challengeUUID)
	if err != nil {
		return sqlc.Challenge{}, err
	}

	if challenge.Type == string(runtime.TypeWebShared) {
		if !challenge.Image.Valid || !challenge.InternalPort.Valid {
			return sqlc.Challenge{}, errors.New("challenge image is not configured")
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