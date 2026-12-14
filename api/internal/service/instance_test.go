package service

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	sqlc "github.com/sunak-tech/CTFbasis/api/db/sqlc"
	"github.com/sunak-tech/CTFbasis/api/internal/config"
	"github.com/sunak-tech/CTFbasis/api/internal/db"
	"github.com/sunak-tech/CTFbasis/api/internal/runtime"
)

type spyDestroyDriver struct {
	destroyCalls []runtime.InstanceRef
	destroyErr   error
}

func (s *spyDestroyDriver) Spawn(_ context.Context, _ runtime.SpawnRequest) (*runtime.ConnectionInfo, error) {
	return nil, nil
}
func (s *spyDestroyDriver) Destroy(_ context.Context, ref runtime.InstanceRef) error {
	s.destroyCalls = append(s.destroyCalls, ref)
	return s.destroyErr
}
func (s *spyDestroyDriver) Status(_ context.Context, _ runtime.InstanceRef) (*runtime.InstanceStatus, error) {
	return nil, nil
}
func (s *spyDestroyDriver) Restart(_ context.Context, _ runtime.InstanceRef) error {
	return nil
}

type svcStubQueryFunc func(query string, args []driver.NamedValue) ([]string, [][]driver.Value, error)
type svcStubExecFunc func(query string, args []driver.NamedValue) error

type svcStubConnector struct {
	queryFn svcStubQueryFunc
	execFn  svcStubExecFunc
}

func (c *svcStubConnector) Connect(context.Context) (driver.Conn, error) {
	return &svcStubConn{queryFn: c.queryFn, execFn: c.execFn}, nil
}
func (c *svcStubConnector) Driver() driver.Driver { return svcStubDriver{} }

type svcStubDriver struct{}

func (svcStubDriver) Open(string) (driver.Conn, error) { return nil, errors.New("use sql.OpenDB") }

type svcStubConn struct {
	queryFn svcStubQueryFunc
	execFn  svcStubExecFunc
}

func (c *svcStubConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("not implemented") }
func (c *svcStubConn) Close() error                        { return nil }
func (c *svcStubConn) Begin() (driver.Tx, error)           { return nil, errors.New("not implemented") }

func (c *svcStubConn) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	cols, rows, err := c.queryFn(query, args)
	if err != nil {
		return nil, err
	}
	return &svcStubRows{cols: cols, rows: rows}, nil
}

func (c *svcStubConn) ExecContext(_ context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	if c.execFn != nil {
		if err := c.execFn(query, args); err != nil {
			return nil, err
		}
	}
	return driver.RowsAffected(1), nil
}

type svcStubRows struct {
	cols []string
	rows [][]driver.Value
	idx  int
}

func (r *svcStubRows) Columns() []string { return r.cols }
func (r *svcStubRows) Close() error      { return nil }
func (r *svcStubRows) Next(dest []driver.Value) error {
	if r.idx >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.idx])
	r.idx++
	return nil
}

var instanceRowCols = []string{
	"id", "challenge_id", "user_id", "phase",
	"conn_type", "conn_url", "conn_host", "conn_port",
	"expires_at", "created_at", "terminating_at",
}

var challengeRowCols = []string{
	"id", "title", "description", "category", "difficulty", "author_id",
	"type", "image", "internal_port", "compose_hash", "resource_cpu",
	"resource_memory", "ttl_seconds", "published", "created_at", "updated_at", "runtime_class",
}

func instanceRowValues(inst sqlc.Instance) []driver.Value {
	return []driver.Value{
		inst.ID.String(),
		inst.ChallengeID.String(),
		inst.UserID.String(),
		inst.Phase,
		nil, nil, nil, nil,
		inst.ExpiresAt,
		inst.CreatedAt,
		nil,
	}
}

func challengeRowValues(ch sqlc.Challenge) []driver.Value {
	return []driver.Value{
		ch.ID.String(),
		ch.Title,
		ch.Description,
		"pwn",
		"easy",
		ch.AuthorID.String(),
		ch.Type,
		"reg/chall@sha256:abc",
		int64(9999),
		nil,
		"500m",
		"256Mi",
		int64(1800),
		true,
		ch.CreatedAt,
		ch.UpdatedAt,
		"",
	}
}

func newServiceStubDB(t *testing.T, queryFn svcStubQueryFunc, execFn svcStubExecFunc) *db.DB {
	t.Helper()
	sqlDB := sql.OpenDB(&svcStubConnector{queryFn: queryFn, execFn: execFn})
	t.Cleanup(func() { _ = sqlDB.Close() })
	return &db.DB{
		Queries: sqlc.New(sqlDB),
		SqlDB:   sqlDB,
	}
}

func TestForceDestroyInstance(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()

	t.Run("invalid UUID returns ErrInvalidInput", func(t *testing.T) {
		svc := NewInstanceService(nil, &spyDestroyDriver{}, &config.Config{})
		err := svc.ForceDestroyInstance(ctx, "not-a-uuid")
		if !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("expected ErrInvalidInput, got %v", err)
		}
	})

	t.Run("not found returns ErrInstanceNotFound", func(t *testing.T) {
		d := newServiceStubDB(t, func(query string, _ []driver.NamedValue) ([]string, [][]driver.Value, error) {
			if strings.Contains(query, "FROM instances WHERE id") {
				return instanceRowCols, nil, nil
			}
			return nil, nil, fmt.Errorf("unexpected query: %s", query)
		}, nil)
		svc := NewInstanceService(d, &spyDestroyDriver{}, &config.Config{})
		err := svc.ForceDestroyInstance(ctx, uuid.New().String())
		if !errors.Is(err, ErrInstanceNotFound) {
			t.Fatalf("expected ErrInstanceNotFound, got %v", err)
		}
	})

	t.Run("already terminated instance is no-op", func(t *testing.T) {
		inst := sqlc.Instance{
			ID:          uuid.New(),
			ChallengeID: uuid.New(),
			UserID:      uuid.New(),
			Phase:       "terminated",
			ExpiresAt:   now.Add(time.Hour),
			CreatedAt:   now,
		}
		drv := &spyDestroyDriver{}
		d := newServiceStubDB(t, func(query string, _ []driver.NamedValue) ([]string, [][]driver.Value, error) {
			if strings.Contains(query, "FROM instances WHERE id") {
				return instanceRowCols, [][]driver.Value{instanceRowValues(inst)}, nil
			}
			return nil, nil, fmt.Errorf("unexpected query: %s", query)
		}, nil)
		svc := NewInstanceService(d, drv, &config.Config{})
		if err := svc.ForceDestroyInstance(ctx, inst.ID.String()); err != nil {
			t.Fatalf("expected nil for terminated instance, got %v", err)
		}
		if len(drv.destroyCalls) != 0 {
			t.Fatalf("expected 0 driver.Destroy calls for terminated instance, got %d", len(drv.destroyCalls))
		}
	})

	t.Run("active instance destroyed without owner check", func(t *testing.T) {
		inst := sqlc.Instance{
			ID:          uuid.New(),
			ChallengeID: uuid.New(),
			UserID:      uuid.New(),
			Phase:       "running",
			ExpiresAt:   now.Add(time.Hour),
			CreatedAt:   now,
		}
		ch := sqlc.Challenge{
			ID:        inst.ChallengeID,
			Title:     "pwn1",
			Type:      string(runtime.TypePwn),
			AuthorID:  uuid.New(),
			CreatedAt: now,
			UpdatedAt: now,
		}
		var phases []string
		var portReleased bool

		d := newServiceStubDB(t, func(query string, args []driver.NamedValue) ([]string, [][]driver.Value, error) {
			switch {
			case strings.Contains(query, "FROM instances WHERE id"):
				return instanceRowCols, [][]driver.Value{instanceRowValues(inst)}, nil
			case strings.Contains(query, "FROM challenges WHERE id"):
				return challengeRowCols, [][]driver.Value{challengeRowValues(ch)}, nil
			case strings.Contains(query, "UPDATE instances"):
				phase := args[1].Value.(string)
				phases = append(phases, phase)
				updated := inst
				updated.Phase = phase
				return instanceRowCols, [][]driver.Value{instanceRowValues(updated)}, nil
			default:
				return nil, nil, fmt.Errorf("unexpected query: %s", query)
			}
		}, func(query string, _ []driver.NamedValue) error {
			if strings.Contains(query, "DELETE FROM tcp_port_allocations") {
				portReleased = true
			}
			return nil
		})
		drv := &spyDestroyDriver{}
		svc := NewInstanceService(d, drv, &config.Config{})

		if err := svc.ForceDestroyInstance(ctx, inst.ID.String()); err != nil {
			t.Fatalf("ForceDestroyInstance failed: %v", err)
		}
		if len(drv.destroyCalls) != 1 {
			t.Fatalf("expected 1 driver.Destroy call, got %d", len(drv.destroyCalls))
		}
		if drv.destroyCalls[0].InstanceID != inst.ID.String() || drv.destroyCalls[0].ChallengeType != runtime.TypePwn {
			t.Fatalf("unexpected InstanceRef: %+v", drv.destroyCalls[0])
		}
		if !portReleased {
			t.Fatal("expected ReleasePort to be called")
		}
		if len(phases) != 2 || phases[0] != "terminating" || phases[1] != "terminated" {
			t.Fatalf("phase transitions = %v, want [terminating terminated]", phases)
		}
	})
}
