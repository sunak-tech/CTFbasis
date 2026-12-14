package service

import (
	"context"
	"database/sql"
	"testing"

	"github.com/google/uuid"
	sqlc "github.com/sunak-tech/CTFbasis/api/db/sqlc"
	"github.com/sunak-tech/CTFbasis/api/internal/config"
	"github.com/sunak-tech/CTFbasis/api/internal/runtime"
)

type spyDriver struct {
	spawnCalls []runtime.SpawnRequest
}

func (s *spyDriver) Spawn(_ context.Context, req runtime.SpawnRequest) (*runtime.ConnectionInfo, error) {
	s.spawnCalls = append(s.spawnCalls, req)
	return &runtime.ConnectionInfo{Type: runtime.ConnectionTypeURL, URL: "http://example.test"}, nil
}

func (s *spyDriver) Destroy(_ context.Context, _ runtime.InstanceRef) error {
	return nil
}

func (s *spyDriver) Status(_ context.Context, _ runtime.InstanceRef) (*runtime.InstanceStatus, error) {
	return nil, nil
}

func (s *spyDriver) Restart(_ context.Context, _ runtime.InstanceRef) error {
	return nil
}

func TestReconcilePublishedWebShared(t *testing.T) {
	ctx := context.Background()
	challID := uuid.New()

	t.Run("published web_shared triggers driver.Spawn", func(t *testing.T) {
		drv := &spyDriver{}
		svc := &ChallengeService{
			cfg:    &config.Config{DefaultTTLSeconds: 1800},
			driver: drv,
		}

		ch := sqlc.Challenge{
			ID:             challID,
			Type:           string(runtime.TypeWebShared),
			Published:      true,
			Image:          sql.NullString{String: "reg:5000/challenges/x@sha256:abc", Valid: true},
			InternalPort:   sql.NullInt32{Int32: 8080, Valid: true},
			ResourceCpu:    "0.5",
			ResourceMemory: "256Mi",
			TtlSeconds:     1800,
		}
		if err := svc.reconcilePublishedWebShared(ctx, ch); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(drv.spawnCalls) != 1 {
			t.Fatalf("expected 1 Spawn call, got %d", len(drv.spawnCalls))
		}
		got := drv.spawnCalls[0]
		if got.InternalPort != 8080 || got.Image != ch.Image.String || got.ChallengeType != runtime.TypeWebShared {
			t.Fatalf("unexpected SpawnRequest: %+v", got)
		}
	})

	t.Run("draft web_shared is no-op", func(t *testing.T) {
		drv := &spyDriver{}
		svc := &ChallengeService{driver: drv}

		ch := sqlc.Challenge{
			ID:           challID,
			Type:         string(runtime.TypeWebShared),
			Published:    false,
			Image:        sql.NullString{String: "reg:5000/challenges/x@sha256:abc", Valid: true},
			InternalPort: sql.NullInt32{Int32: 8080, Valid: true},
		}
		if err := svc.reconcilePublishedWebShared(ctx, ch); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(drv.spawnCalls) != 0 {
			t.Fatalf("expected 0 Spawn calls for draft, got %d", len(drv.spawnCalls))
		}
	})

	t.Run("published pwn is no-op", func(t *testing.T) {
		drv := &spyDriver{}
		svc := &ChallengeService{driver: drv}

		ch := sqlc.Challenge{
			ID:           challID,
			Type:         string(runtime.TypePwn),
			Published:    true,
			Image:        sql.NullString{String: "reg:5000/challenges/x@sha256:abc", Valid: true},
			InternalPort: sql.NullInt32{Int32: 9999, Valid: true},
		}
		if err := svc.reconcilePublishedWebShared(ctx, ch); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(drv.spawnCalls) != 0 {
			t.Fatalf("expected 0 Spawn calls for pwn, got %d", len(drv.spawnCalls))
		}
	})
}

func TestValidateChallengeResources(t *testing.T) {
	validCPUs := []string{"100m", "0.5", "1", "4"}
	for _, v := range validCPUs {
		if err := validateChallengeResourceCPU(v); err != nil {
			t.Errorf("expected CPU %q to be valid, got %v", v, err)
		}
	}
	invalidCPUs := []string{"invalid", "0", "-100m", "5"}
	for _, v := range invalidCPUs {
		if err := validateChallengeResourceCPU(v); err == nil {
			t.Errorf("expected CPU %q to be invalid", v)
		}
	}

	validMems := []string{"64Mi", "256Mi", "1Gi", "4Gi"}
	for _, v := range validMems {
		if err := validateChallengeResourceMemory(v); err != nil {
			t.Errorf("expected Memory %q to be valid, got %v", v, err)
		}
	}
	invalidMems := []string{"not-a-mem", "0", "-128Mi", "8Gi"}
	for _, v := range invalidMems {
		if err := validateChallengeResourceMemory(v); err == nil {
			t.Errorf("expected Memory %q to be invalid", v)
		}
	}
}
