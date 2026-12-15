package handler

import (
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/labstack/echo/v4"
	sqlc "github.com/sunak-tech/CTFbasis/api/db/sqlc"
	"github.com/sunak-tech/CTFbasis/api/internal/auth"
	"github.com/sunak-tech/CTFbasis/api/internal/config"
)

func TestCreateAdminUser(t *testing.T) {
	t.Run("creates user with 201, trims username, hashes password, omits hashed_password", func(t *testing.T) {
		for _, role := range []string{"admin", "author", "player"} {
			t.Run("role="+role, func(t *testing.T) {
				createdID := uuid.New()
				var capturedUsername, capturedHash, capturedRole string
				var capturedCTFd any

				d := newStubDB(t, func(query string, args []driver.NamedValue) ([]string, [][]driver.Value, error) {
					if strings.Contains(query, "INSERT INTO users") {
						capturedUsername = args[0].Value.(string)
						capturedHash = args[1].Value.(string)
						capturedRole = args[2].Value.(string)
						capturedCTFd = args[3].Value
						u := sqlc.User{
							ID:             createdID,
							Username:       capturedUsername,
							HashedPassword: capturedHash,
							Role:           capturedRole,
							CreatedAt:      time.Now().UTC(),
						}
						return userRowCols, [][]driver.Value{userRowValues(u)}, nil
					}
					return nil, nil, fmt.Errorf("unexpected query: %s", query)
				})

				h := New(d, &config.Config{Debug: false}, nil, nil, nil)
				e := echo.New()

				body := fmt.Sprintf(`{"username":"  staff_%s  ","password":"super-strong-pw","role":%q}`, role, role)
				req := httptest.NewRequest(http.MethodPost, "/api/admin/users", strings.NewReader(body))
				req.Header.Set("Content-Type", "application/json")
				rec := httptest.NewRecorder()

				if err := h.CreateAdminUser(e.NewContext(req, rec)); err != nil {
					t.Fatalf("CreateAdminUser returned error: %v", err)
				}
				if rec.Code != http.StatusCreated {
					t.Fatalf("status = %d, want %d (body=%s)", rec.Code, http.StatusCreated, rec.Body.String())
				}

				if capturedUsername != "staff_"+role {
					t.Fatalf("captured username = %q, want %q", capturedUsername, "staff_"+role)
				}
				if capturedRole != role {
					t.Fatalf("captured role = %q, want %q", capturedRole, role)
				}
				if capturedCTFd != nil {
					t.Fatalf("expected NULL ctfd_user_id, got %v", capturedCTFd)
				}
				if !auth.CheckPassword("super-strong-pw", capturedHash) {
					t.Fatal("stored password hash does not verify against plaintext password")
				}

				var raw map[string]any
				if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
					t.Fatalf("unmarshal response: %v", err)
				}
				if _, hasHash := raw["hashed_password"]; hasHash {
					t.Fatalf("response must NOT contain hashed_password: %s", rec.Body.String())
				}
				if _, hasPass := raw["password"]; hasPass {
					t.Fatalf("response must NOT contain password: %s", rec.Body.String())
				}
				if raw["id"] != createdID.String() || raw["username"] != "staff_"+role || raw["role"] != role {
					t.Fatalf("unexpected response body: %v", raw)
				}
			})
		}
	})

	t.Run("enforces password min length 12 in production and 8 in debug", func(t *testing.T) {
		tests := []struct {
			name     string
			debug    bool
			password string
			wantCode int
		}{
			{"prod rejects 11 chars", false, "12345678901", http.StatusBadRequest},
			{"prod accepts 12 chars", false, "123456789012", http.StatusCreated},
			{"debug rejects 7 chars", true, "1234567", http.StatusBadRequest},
			{"debug accepts 8 chars", true, "12345678", http.StatusCreated},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				d := newStubDB(t, func(query string, args []driver.NamedValue) ([]string, [][]driver.Value, error) {
					if strings.Contains(query, "INSERT INTO users") {
						u := sqlc.User{
							ID:             uuid.New(),
							Username:       args[0].Value.(string),
							HashedPassword: args[1].Value.(string),
							Role:           args[2].Value.(string),
							CreatedAt:      time.Now().UTC(),
						}
						return userRowCols, [][]driver.Value{userRowValues(u)}, nil
					}
					return nil, nil, fmt.Errorf("unexpected query: %s", query)
				})
				h := New(d, &config.Config{Debug: tc.debug}, nil, nil, nil)
				e := echo.New()

				body := fmt.Sprintf(`{"username":"alice","password":%q,"role":"author"}`, tc.password)
				req := httptest.NewRequest(http.MethodPost, "/api/admin/users", strings.NewReader(body))
				req.Header.Set("Content-Type", "application/json")
				rec := httptest.NewRecorder()

				err := h.CreateAdminUser(e.NewContext(req, rec))
				if tc.wantCode == http.StatusCreated {
					if err != nil {
						t.Fatalf("unexpected error: %v", err)
					}
					if rec.Code != http.StatusCreated {
						t.Fatalf("status = %d, want 201", rec.Code)
					}
					return
				}
				var httpErr *echo.HTTPError
				if !errors.As(err, &httpErr) || httpErr.Code != tc.wantCode {
					t.Fatalf("expected status %d, got err=%v", tc.wantCode, err)
				}
			})
		}
	})

	t.Run("rejects empty username and invalid role with 400", func(t *testing.T) {
		h := New(nil, &config.Config{Debug: true}, nil, nil, nil)
		e := echo.New()

		badBodies := []string{
			`{"username":"","password":"password1234","role":"author"}`,
			`{"username":"   ","password":"password1234","role":"author"}`,
			`{"username":"alice","password":"password1234","role":"superadmin"}`,
			`{"username":"alice","password":"password1234","role":""}`,
			`{invalid-json`,
		}
		for _, body := range badBodies {
			req := httptest.NewRequest(http.MethodPost, "/api/admin/users", strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()

			err := h.CreateAdminUser(e.NewContext(req, rec))
			var httpErr *echo.HTTPError
			if !errors.As(err, &httpErr) || httpErr.Code != http.StatusBadRequest {
				t.Fatalf("body=%s: expected 400 BadRequest, got %v", body, err)
			}
		}
	})

	t.Run("maps duplicate username (23505) to 409 Conflict", func(t *testing.T) {
		d := newStubDB(t, func(query string, _ []driver.NamedValue) ([]string, [][]driver.Value, error) {
			if strings.Contains(query, "INSERT INTO users") {
				return nil, nil, &pgconn.PgError{Code: pgUniqueViolationCode}
			}
			return nil, nil, fmt.Errorf("unexpected query: %s", query)
		})
		h := New(d, &config.Config{Debug: false}, nil, nil, nil)
		e := echo.New()

		req := httptest.NewRequest(http.MethodPost, "/api/admin/users", strings.NewReader(`{"username":"dup","password":"longpassword12","role":"author"}`))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()

		err := h.CreateAdminUser(e.NewContext(req, rec))
		var httpErr *echo.HTTPError
		if !errors.As(err, &httpErr) || httpErr.Code != http.StatusConflict {
			t.Fatalf("expected 409 Conflict, got %v", err)
		}
	})
}
