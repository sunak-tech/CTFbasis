package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"
	"github.com/sunak-tech/CTFbasis/api/db/migrations"
)

const defaultMigrateTimeout = 60 * time.Second

func newMigrationProvider(sqlDB *sql.DB, fsys fs.FS) (*goose.Provider, error) {
	locker, err := lock.NewPostgresSessionLocker(
		lock.WithLockTimeout(1, 60),
		lock.WithUnlockTimeout(1, 10),
	)
	if err != nil {
		return nil, fmt.Errorf("create postgres session locker: %w", err)
	}

	provider, err := goose.NewProvider(
		goose.DialectPostgres,
		sqlDB,
		fsys,
		goose.WithSessionLocker(locker),
		goose.WithDisableGlobalRegistry(true),
		goose.WithSlog(slog.Default()),
	)
	if err != nil {
		return nil, fmt.Errorf("create goose provider: %w", err)
	}

	return provider, nil
}

// Migrate runs embedded Goose SQL migrations against PostgreSQL under a session-level
// advisory lock so simultaneous multi-replica startups never race on schema changes.
func (d *DB) Migrate(ctx context.Context) error {
	if d == nil || d.Pool == nil {
		return errors.New("db pool is nil")
	}

	// stdlib.OpenDBFromPool returns a *sql.DB wrapper whose Close does not close d.Pool.
	sqlDB := stdlib.OpenDBFromPool(d.Pool)
	defer func() {
		if err := sqlDB.Close(); err != nil {
			slog.Warn("failed to close migration sql.DB wrapper", "err", err)
		}
	}()

	return migrateWithDB(ctx, sqlDB, migrations.FS)
}

func migrateWithDB(ctx context.Context, sqlDB *sql.DB, fsys fs.FS) error {
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, defaultMigrateTimeout)
		defer cancel()
	}

	provider, err := newMigrationProvider(sqlDB, fsys)
	if err != nil {
		return err
	}

	results, err := provider.Up(ctx)
	if err != nil {
		var partialErr *goose.PartialError
		if errors.As(err, &partialErr) && len(partialErr.Applied) > 0 {
			logMigrationResults(partialErr.Applied)
		}
		return fmt.Errorf("apply database migrations: %w", err)
	}

	logMigrationResults(results)
	return nil
}

func logMigrationResults(results []*goose.MigrationResult) {
	if len(results) == 0 {
		slog.Info("database migrations up to date", "applied", 0)
		return
	}

	versions := make([]int64, 0, len(results))
	for _, res := range results {
		if res == nil || res.Source == nil {
			continue
		}
		versions = append(versions, res.Source.Version)
		slog.Info(
			"applied database migration",
			"version", res.Source.Version,
			"source", res.Source.Path,
			"duration", res.Duration.String(),
			"empty", res.Empty,
		)
	}

	slog.Info("database migrations complete", "applied", len(versions), "versions", versions)
}
