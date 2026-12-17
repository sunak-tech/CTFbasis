package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	sqlc "github.com/sunak-tech/CTFbasis/api/db/sqlc"
	"github.com/sunak-tech/CTFbasis/api/internal/auth"
	"github.com/sunak-tech/CTFbasis/api/internal/config"
	"github.com/sunak-tech/CTFbasis/api/internal/db"
	"github.com/sunak-tech/CTFbasis/api/internal/router"
	"github.com/sunak-tech/CTFbasis/api/internal/worker"
)

const (
	pgUniqueViolationCode = "23505"
	startupMigrateTimeout = 60 * time.Second
)

type bootstrapUserQuerier interface {
	ListUsers(ctx context.Context) ([]sqlc.User, error)
	CreateUser(ctx context.Context, arg sqlc.CreateUserParams) (sqlc.User, error)
}

// bootstrapAdmin は BOOTSTRAP_ADMIN_USERNAME / BOOTSTRAP_ADMIN_PASSWORD が両方設定されており、
// かつ既存の admin ロールユーザーが 0 人のときのみ初回管理者アカウントを 1 回作成する。
// パスワードはいかなる場合もログ出力しない。
func bootstrapAdmin(ctx context.Context, queries bootstrapUserQuerier, cfg *config.Config) error {
	if cfg == nil || cfg.BootstrapAdminUsername == "" || cfg.BootstrapAdminPassword == "" {
		return nil
	}

	users, err := queries.ListUsers(ctx)
	if err != nil {
		return fmt.Errorf("list users: %w", err)
	}
	for _, u := range users {
		if u.Role == "admin" {
			slog.Info("bootstrap admin skipped: admin user already exists")
			return nil
		}
	}

	hashed, err := auth.HashPassword(cfg.BootstrapAdminPassword)
	if err != nil {
		return fmt.Errorf("hash bootstrap admin password: %w", err)
	}

	user, err := queries.CreateUser(ctx, sqlc.CreateUserParams{
		Username:       cfg.BootstrapAdminUsername,
		HashedPassword: hashed,
		Role:           "admin",
	})
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == pgUniqueViolationCode {
			slog.Info("bootstrap admin skipped: username already exists", "username", cfg.BootstrapAdminUsername)
			return nil
		}
		return fmt.Errorf("create bootstrap admin user: %w", err)
	}

	slog.Info("bootstrap admin user created", "username", user.Username)
	return nil
}

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("failed to load config: %v", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	d, err := db.New(ctx, cfg)
	if err != nil {
		log.Fatalf("failed to connect to db: %v", err)
	}
	defer d.Pool.Close()

	if cfg.AutoMigrate {
		migrateCtx, cancel := context.WithTimeout(ctx, startupMigrateTimeout)
		err := d.Migrate(migrateCtx)
		cancel()
		if err != nil {
			slog.Error("failed to run database migrations", "err", err)
			d.Pool.Close()
			os.Exit(1)
		}
	}

	if err := bootstrapAdmin(ctx, d.Queries, cfg); err != nil {
		log.Fatalf("failed to bootstrap admin user: %v", err)
	}

	e, instanceService := router.New(cfg, d)

	cleanupWorker := worker.NewCleanupWorker(instanceService, time.Duration(cfg.CleanupIntervalSeconds)*time.Second)
	go cleanupWorker.Run(ctx)

	serverErr := make(chan error, 1)
	go func() {
		if err := e.Start(":" + cfg.Port); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErr <- err
		}
		close(serverErr)
	}()

	select {
	case err := <-serverErr:
		if err != nil {
			log.Fatalf("server error: %v", err)
		}
	case <-ctx.Done():
		slog.Info("shutting down gracefully...")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := e.Shutdown(shutdownCtx); err != nil {
			slog.Error("graceful shutdown failed", "err", err)
		}
	}
}
