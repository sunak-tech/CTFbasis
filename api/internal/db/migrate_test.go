package db

import (
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/sunak-tech/CTFbasis/api/db/migrations"
)

func TestEmbeddedMigrationsFS(t *testing.T) {
	entries, err := fs.ReadDir(migrations.FS, ".")
	if err != nil {
		t.Fatalf("fs.ReadDir(migrations.FS) failed: %v", err)
	}

	wantFiles := []string{
		"00001_init.sql",
		"00002_add_ctfd_user_id.sql",
		"00003_security_hardening.sql",
	}

	gotFiles := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			t.Fatalf("unexpected directory in migrations.FS: %s", entry.Name())
		}
		gotFiles = append(gotFiles, entry.Name())
	}

	if !reflect.DeepEqual(gotFiles, wantFiles) {
		t.Fatalf("embedded migration files = %v, want %v", gotFiles, wantFiles)
	}

	for _, name := range wantFiles {
		data, err := fs.ReadFile(migrations.FS, name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		content := string(data)
		if !strings.Contains(content, "-- +goose Up") {
			t.Fatalf("%s missing '-- +goose Up' directive", name)
		}
		if !strings.Contains(content, "-- +goose Down") {
			t.Fatalf("%s missing '-- +goose Down' directive", name)
		}
	}
}

func TestNewMigrationProvider_ListsEmbeddedSources(t *testing.T) {
	sqlDB, err := sql.Open("pgx", "postgres://user:pass@127.0.0.1:1/testdb?sslmode=disable")
	if err != nil {
		t.Fatalf("sql.Open failed: %v", err)
	}
	defer sqlDB.Close()

	provider, err := newMigrationProvider(sqlDB, migrations.FS)
	if err != nil {
		t.Fatalf("newMigrationProvider failed: %v", err)
	}

	sources := provider.ListSources()
	want := []goose.Source{
		{Type: goose.TypeSQL, Path: "00001_init.sql", Version: 1},
		{Type: goose.TypeSQL, Path: "00002_add_ctfd_user_id.sql", Version: 2},
		{Type: goose.TypeSQL, Path: "00003_security_hardening.sql", Version: 3},
	}

	if len(sources) != len(want) {
		t.Fatalf("len(sources) = %d, want %d", len(sources), len(want))
	}
	for i, w := range want {
		got := *sources[i]
		if got != w {
			t.Fatalf("source[%d] = %+v, want %+v", i, got, w)
		}
	}
}

func TestNewMigrationProvider_NilDBReturnsError(t *testing.T) {
	if _, err := newMigrationProvider(nil, migrations.FS); err == nil {
		t.Fatal("expected error when sqlDB is nil, got nil")
	}
}

func TestDBMigrate_NilGuard(t *testing.T) {
	var nilDB *DB
	if err := nilDB.Migrate(context.Background()); err == nil {
		t.Fatal("expected error for nil *DB, got nil")
	}
	if err := (&DB{}).Migrate(context.Background()); err == nil {
		t.Fatal("expected error for DB with nil Pool, got nil")
	}
}

func TestOpenDBFromPoolClose_DoesNotCloseUnderlyingPool(t *testing.T) {
	pool, err := pgxpool.New(context.Background(), "postgres://user:pass@127.0.0.1:1/testdb?sslmode=disable")
	if err != nil {
		t.Fatalf("pgxpool.New failed: %v", err)
	}
	defer pool.Close()

	sqlDB := stdlib.OpenDBFromPool(pool)
	if err := sqlDB.Close(); err != nil {
		t.Fatalf("sqlDB.Close failed: %v", err)
	}

	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()

	// If pool were closed by sqlDB.Close(), Acquire would return "closed pool"
	// instead of context.Canceled.
	_, err = pool.Acquire(canceledCtx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("pool.Acquire after sqlDB.Close returned %v, want context.Canceled (pool must remain open)", err)
	}
}

func TestMigrateWithDB_ParsesAndAppliesAllEmbeddedMigrationsWithSessionLock(t *testing.T) {
	var logBuf bytes.Buffer
	origLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logBuf, nil)))
	t.Cleanup(func() { slog.SetDefault(origLogger) })

	fake := &fakePostgresState{}
	sqlDB := sql.OpenDB(&fakePostgresConnector{state: fake})
	defer sqlDB.Close()

	// First run: applies 00001..00003 under session advisory lock.
	if err := migrateWithDB(context.Background(), sqlDB, migrations.FS); err != nil {
		t.Fatalf("first migrateWithDB failed: %v", err)
	}

	if fake.lockCount != 1 {
		t.Fatalf("pg_try_advisory_lock calls = %d, want 1", fake.lockCount)
	}
	if fake.unlockCount != 1 {
		t.Fatalf("pg_advisory_unlock calls = %d, want 1", fake.unlockCount)
	}
	if !reflect.DeepEqual(fake.appliedVersions, []int64{1, 2, 3}) {
		t.Fatalf("appliedVersions = %v, want [1 2 3]", fake.appliedVersions)
	}

	joinedSQL := strings.Join(fake.executedDDL, "\n")
	for _, snippet := range []string{
		"CREATE TABLE users",
		"CREATE TABLE challenges",
		"CREATE TABLE instances",
		"CREATE TABLE ssh_credentials",
		"CREATE TABLE tcp_port_allocations",
		"ADD COLUMN ctfd_user_id",
		"ADD COLUMN runtime_class",
		"ADD COLUMN terminating_at",
	} {
		if !strings.Contains(joinedSQL, snippet) {
			t.Fatalf("expected executed DDL to contain %q; executed statements:\n%s", snippet, joinedSQL)
		}
	}

	logged := logBuf.String()
	for _, wantLog := range []string{
		"applied database migration",
		"00001_init.sql",
		"00002_add_ctfd_user_id.sql",
		"00003_security_hardening.sql",
		"database migrations complete",
	} {
		if !strings.Contains(logged, wantLog) {
			t.Fatalf("expected slog output to contain %q, got:\n%s", wantLog, logged)
		}
	}

	// Second run: idempotent no-op when all migrations are already applied.
	logBuf.Reset()
	ddlCountBefore := len(fake.executedDDL)

	if err := migrateWithDB(context.Background(), sqlDB, migrations.FS); err != nil {
		t.Fatalf("second migrateWithDB failed: %v", err)
	}

	// goose.Provider.Up short-circuits via HasPending when no migrations remain,
	// avoiding unnecessary advisory lock acquisitions on already-migrated restarts.
	if fake.lockCount != 1 || fake.unlockCount != 1 {
		t.Fatalf("lock/unlock counts after second run = %d/%d, want 1/1", fake.lockCount, fake.unlockCount)
	}
	if len(fake.executedDDL) != ddlCountBefore {
		t.Fatalf("expected 0 new DDL statements on second run, got %d", len(fake.executedDDL)-ddlCountBefore)
	}
	if !strings.Contains(logBuf.String(), "database migrations up to date") {
		t.Fatalf("expected up-to-date log on second run, got:\n%s", logBuf.String())
	}
	if !fake.sawDeadline {
		t.Fatal("expected migrateWithDB to apply a default context deadline when caller passes context.Background()")
	}
}

func TestMigrateWithDB_ContextTimeoutAndCancelFailFast(t *testing.T) {
	t.Run("timeout while advisory lock is contended fails fast", func(t *testing.T) {
		fake := &fakePostgresState{denyLock: true}
		sqlDB := sql.OpenDB(&fakePostgresConnector{state: fake})
		defer sqlDB.Close()

		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()

		start := time.Now()
		err := migrateWithDB(ctx, sqlDB, migrations.FS)
		elapsed := time.Since(start)
		if err == nil {
			t.Fatal("expected timeout error when advisory lock is held, got nil")
		}
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("expected context.DeadlineExceeded, got: %v", err)
		}
		if elapsed > 2*time.Second {
			t.Fatalf("migrateWithDB took %v to abort on timed-out context, expected fast failure", elapsed)
		}
	})

	t.Run("already canceled context fails immediately", func(t *testing.T) {
		fake := &fakePostgresState{}
		sqlDB := sql.OpenDB(&fakePostgresConnector{state: fake})
		defer sqlDB.Close()

		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		err := migrateWithDB(ctx, sqlDB, migrations.FS)
		if err == nil {
			t.Fatal("expected error on canceled context, got nil")
		}
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got: %v", err)
		}
	})
}

// --- Minimal in-memory PostgreSQL driver stub for testing goose.Provider + PostgresSessionLocker ---

type fakePostgresState struct {
	mu              sync.Mutex
	tableExists     bool
	denyLock        bool
	sawDeadline     bool
	lockCount       int
	unlockCount     int
	appliedVersions []int64
	executedDDL     []string
}

type fakePostgresConnector struct {
	state *fakePostgresState
}

func (c *fakePostgresConnector) Connect(context.Context) (driver.Conn, error) {
	return &fakePostgresConn{state: c.state}, nil
}

func (c *fakePostgresConnector) Driver() driver.Driver { return &fakePostgresDriver{state: c.state} }

type fakePostgresDriver struct {
	state *fakePostgresState
}

func (d *fakePostgresDriver) Open(string) (driver.Conn, error) {
	return &fakePostgresConn{state: d.state}, nil
}

type fakePostgresConn struct {
	state *fakePostgresState
}

func (c *fakePostgresConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("Prepare not implemented in stub")
}
func (c *fakePostgresConn) Close() error              { return nil }
func (c *fakePostgresConn) Begin() (driver.Tx, error) { return &fakePostgresTx{}, nil }
func (c *fakePostgresConn) BeginTx(context.Context, driver.TxOptions) (driver.Tx, error) {
	return &fakePostgresTx{}, nil
}

func (c *fakePostgresConn) QueryContext(ctx context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c.state.mu.Lock()
	defer c.state.mu.Unlock()
	if _, ok := ctx.Deadline(); ok {
		c.state.sawDeadline = true
	}

	q := strings.TrimSpace(query)
	switch {
	case strings.Contains(q, "pg_try_advisory_lock"):
		c.state.lockCount++
		return &fakeRows{cols: []string{"pg_try_advisory_lock"}, data: [][]driver.Value{{!c.state.denyLock}}}, nil
	case strings.Contains(q, "pg_advisory_unlock"):
		c.state.unlockCount++
		return &fakeRows{cols: []string{"pg_advisory_unlock"}, data: [][]driver.Value{{true}}}, nil
	case strings.Contains(strings.ToUpper(q), "SELECT EXISTS"):
		return &fakeRows{cols: []string{"exists"}, data: [][]driver.Value{{c.state.tableExists}}}, nil
	case strings.Contains(strings.ToLower(q), "select max(version_id)"):
		var maxVer int64
		for _, v := range c.state.appliedVersions {
			if v > maxVer {
				maxVer = v
			}
		}
		return &fakeRows{cols: []string{"max"}, data: [][]driver.Value{{maxVer}}}, nil
	case strings.Contains(q, "version_id") && strings.Contains(q, "is_applied"):
		rows := make([][]driver.Value, 0, len(c.state.appliedVersions)+1)
		// Goose orders DESC by id; return version 0 + applied versions.
		for i := len(c.state.appliedVersions) - 1; i >= 0; i-- {
			rows = append(rows, []driver.Value{c.state.appliedVersions[i], true})
		}
		rows = append(rows, []driver.Value{int64(0), true})
		return &fakeRows{cols: []string{"version_id", "is_applied"}, data: rows}, nil
	default:
		return nil, errors.New("unexpected query in stub: " + q)
	}
}

func (c *fakePostgresConn) ExecContext(_ context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	c.state.mu.Lock()
	defer c.state.mu.Unlock()

	q := strings.TrimSpace(query)
	upper := strings.ToUpper(q)
	switch {
	case strings.Contains(upper, "CREATE TABLE") && strings.Contains(q, "goose_db_version"):
		c.state.tableExists = true
		return driver.RowsAffected(0), nil
	case strings.Contains(upper, "INSERT INTO") && strings.Contains(q, "goose_db_version"):
		if len(args) >= 1 {
			if v, ok := args[0].Value.(int64); ok && v > 0 {
				c.state.appliedVersions = append(c.state.appliedVersions, v)
			}
		}
		return driver.RowsAffected(1), nil
	default:
		c.state.executedDDL = append(c.state.executedDDL, q)
		return driver.RowsAffected(0), nil
	}
}

type fakePostgresTx struct{}

func (t *fakePostgresTx) Commit() error   { return nil }
func (t *fakePostgresTx) Rollback() error { return nil }

type fakeRows struct {
	cols []string
	data [][]driver.Value
	idx  int
}

func (r *fakeRows) Columns() []string { return r.cols }
func (r *fakeRows) Close() error      { return nil }
func (r *fakeRows) Next(dest []driver.Value) error {
	if r.idx >= len(r.data) {
		return io.EOF
	}
	copy(dest, r.data[r.idx])
	r.idx++
	return nil
}
