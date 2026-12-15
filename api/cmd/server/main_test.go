package main

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	sqlc "github.com/sunak-tech/CTFbasis/api/db/sqlc"
	"github.com/sunak-tech/CTFbasis/api/internal/auth"
	"github.com/sunak-tech/CTFbasis/api/internal/config"
)

type stubBootstrapQuerier struct {
	users       []sqlc.User
	listErr     error
	createErr   error
	listCalls   int
	createCalls int
	createdArg  sqlc.CreateUserParams
}

func (s *stubBootstrapQuerier) ListUsers(_ context.Context) ([]sqlc.User, error) {
	s.listCalls++
	if s.listErr != nil {
		return nil, s.listErr
	}
	return s.users, nil
}

func (s *stubBootstrapQuerier) CreateUser(_ context.Context, arg sqlc.CreateUserParams) (sqlc.User, error) {
	s.createCalls++
	s.createdArg = arg
	if s.createErr != nil {
		return sqlc.User{}, s.createErr
	}
	return sqlc.User{
		ID:             uuid.New(),
		Username:       arg.Username,
		HashedPassword: arg.HashedPassword,
		Role:           arg.Role,
		CreatedAt:      time.Now().UTC(),
	}, nil
}

func captureSlog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	orig := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(orig) })
	return &buf
}

func TestBootstrapAdmin_NoOpWhenUnconfigured(t *testing.T) {
	q := &stubBootstrapQuerier{}
	if err := bootstrapAdmin(context.Background(), q, &config.Config{}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if q.listCalls != 0 || q.createCalls != 0 {
		t.Fatalf("expected 0 DB calls when unconfigured, got list=%d create=%d", q.listCalls, q.createCalls)
	}
}

func TestBootstrapAdmin_CreatesWhenZeroAdminsAndNeverLogsPassword(t *testing.T) {
	const secretPass = "UltraSecretBootstrapPass!99"
	logBuf := captureSlog(t)

	q := &stubBootstrapQuerier{
		users: []sqlc.User{
			{ID: uuid.New(), Username: "existing-player", Role: "player"},
			{ID: uuid.New(), Username: "existing-author", Role: "author"},
		},
	}
	cfg := &config.Config{
		BootstrapAdminUsername: "initial-admin",
		BootstrapAdminPassword: secretPass,
	}

	if err := bootstrapAdmin(context.Background(), q, cfg); err != nil {
		t.Fatalf("bootstrapAdmin failed: %v", err)
	}
	if q.createCalls != 1 {
		t.Fatalf("createCalls = %d, want 1", q.createCalls)
	}
	if q.createdArg.Username != "initial-admin" {
		t.Fatalf("created username = %q, want %q", q.createdArg.Username, "initial-admin")
	}
	if q.createdArg.Role != "admin" {
		t.Fatalf("created role = %q, want %q", q.createdArg.Role, "admin")
	}
	if q.createdArg.CtfdUserID.Valid {
		t.Fatal("expected CtfdUserID.Valid = false")
	}
	if !auth.CheckPassword(secretPass, q.createdArg.HashedPassword) {
		t.Fatal("stored bcrypt hash does not match bootstrap password")
	}

	logged := logBuf.String()
	if !strings.Contains(logged, "initial-admin") {
		t.Fatalf("expected username in log output, got: %s", logged)
	}
	if strings.Contains(logged, secretPass) {
		t.Fatalf("log output MUST NOT contain plaintext password: %s", logged)
	}
	if strings.Contains(logged, q.createdArg.HashedPassword) {
		t.Fatalf("log output MUST NOT contain password hash: %s", logged)
	}
}

func TestBootstrapAdmin_SkipsWhenAdminAlreadyExists(t *testing.T) {
	const secretPass = "AnotherSecretPass!1234"
	logBuf := captureSlog(t)

	q := &stubBootstrapQuerier{
		users: []sqlc.User{
			{ID: uuid.New(), Username: "existing-admin", Role: "admin"},
		},
	}
	cfg := &config.Config{
		BootstrapAdminUsername: "initial-admin",
		BootstrapAdminPassword: secretPass,
	}

	if err := bootstrapAdmin(context.Background(), q, cfg); err != nil {
		t.Fatalf("bootstrapAdmin failed: %v", err)
	}
	if q.createCalls != 0 {
		t.Fatalf("expected CreateUser not to be called when admin already exists, got %d", q.createCalls)
	}
	if strings.Contains(logBuf.String(), secretPass) {
		t.Fatalf("log output MUST NOT contain password: %s", logBuf.String())
	}
}

func TestBootstrapAdmin_HandlesUniqueViolationRaceGracefully(t *testing.T) {
	const secretPass = "RaceConditionSecret!1234"
	logBuf := captureSlog(t)

	q := &stubBootstrapQuerier{
		createErr: &pgconn.PgError{Code: pgUniqueViolationCode},
	}
	cfg := &config.Config{
		BootstrapAdminUsername: "initial-admin",
		BootstrapAdminPassword: secretPass,
	}

	if err := bootstrapAdmin(context.Background(), q, cfg); err != nil {
		t.Fatalf("expected 23505 race to be handled gracefully, got error: %v", err)
	}
	if q.createCalls != 1 {
		t.Fatalf("createCalls = %d, want 1", q.createCalls)
	}
	if strings.Contains(logBuf.String(), secretPass) {
		t.Fatalf("log output MUST NOT contain password: %s", logBuf.String())
	}
}

func TestBootstrapAdmin_PropagatesUnexpectedDBError(t *testing.T) {
	const secretPass = "FailureCaseSecret!1234"
	q := &stubBootstrapQuerier{
		createErr: errors.New("connection reset"),
	}
	cfg := &config.Config{
		BootstrapAdminUsername: "initial-admin",
		BootstrapAdminPassword: secretPass,
	}

	err := bootstrapAdmin(context.Background(), q, cfg)
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if strings.Contains(err.Error(), secretPass) {
		t.Fatalf("error message MUST NOT contain password: %v", err)
	}
}
