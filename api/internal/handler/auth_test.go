package handler

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"database/sql/driver"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	sqlc "github.com/sunak-tech/CTFbasis/api/db/sqlc"
	"github.com/sunak-tech/CTFbasis/api/internal/auth"
	"github.com/sunak-tech/CTFbasis/api/internal/config"
	"github.com/sunak-tech/CTFbasis/api/internal/db"
)

// --- In-memory SQL stub for zero-DB handler unit tests ---

type stubQueryFunc func(query string, args []driver.NamedValue) ([]string, [][]driver.Value, error)

type stubSQLConnector struct {
	queryFn stubQueryFunc
}

func (c *stubSQLConnector) Connect(context.Context) (driver.Conn, error) {
	return &stubSQLConn{queryFn: c.queryFn}, nil
}

func (c *stubSQLConnector) Driver() driver.Driver { return stubSQLDriver{} }

type stubSQLDriver struct{}

func (stubSQLDriver) Open(string) (driver.Conn, error) { return nil, errors.New("use sql.OpenDB") }

type stubSQLConn struct {
	queryFn stubQueryFunc
}

func (c *stubSQLConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("not implemented") }
func (c *stubSQLConn) Close() error                        { return nil }
func (c *stubSQLConn) Begin() (driver.Tx, error)           { return nil, errors.New("not implemented") }

func (c *stubSQLConn) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	cols, rows, err := c.queryFn(query, args)
	if err != nil {
		return nil, err
	}
	return &stubSQLRows{cols: cols, rows: rows}, nil
}

type stubSQLRows struct {
	cols []string
	rows [][]driver.Value
	idx  int
}

func (r *stubSQLRows) Columns() []string { return r.cols }
func (r *stubSQLRows) Close() error      { return nil }
func (r *stubSQLRows) Next(dest []driver.Value) error {
	if r.idx >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.idx])
	r.idx++
	return nil
}

func newStubDB(t *testing.T, fn stubQueryFunc) *db.DB {
	t.Helper()
	sqlDB := sql.OpenDB(&stubSQLConnector{queryFn: fn})
	t.Cleanup(func() { _ = sqlDB.Close() })
	return &db.DB{
		Queries: sqlc.New(sqlDB),
		SqlDB:   sqlDB,
	}
}

var userRowCols = []string{"id", "username", "hashed_password", "role", "created_at", "ctfd_user_id"}

func userRowValues(u sqlc.User) []driver.Value {
	var ctfd any
	if u.CtfdUserID.Valid {
		ctfd = u.CtfdUserID.Int64
	}
	return []driver.Value{
		u.ID.String(),
		u.Username,
		u.HashedPassword,
		u.Role,
		u.CreatedAt,
		ctfd,
	}
}

// --- In-memory NonceStore stub ---

type stubNonceStore struct {
	mu      sync.Mutex
	used    map[string]bool
	calls   int
	lastTTL time.Duration
	err     error
}

func (s *stubNonceStore) Consume(_ context.Context, nonce string, ttl time.Duration) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	s.lastTTL = ttl
	if s.err != nil {
		return false, s.err
	}
	if s.used == nil {
		s.used = make(map[string]bool)
	}
	if s.used[nonce] {
		return false, nil
	}
	s.used[nonce] = true
	return true, nil
}

func signSSOPayload(secret string, ctfdUserID int64, username string, ts int64, nonce string) string {
	payload := fmt.Sprintf("%d:%s:%d:%s", ctfdUserID, username, ts, nonce)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(payload))
	return hex.EncodeToString(mac.Sum(nil))
}

func findCookie(t *testing.T, rec *httptest.ResponseRecorder, name string) *http.Cookie {
	t.Helper()
	for _, c := range rec.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	t.Fatalf("cookie %q not found in Set-Cookie headers: %v", name, rec.Header().Values("Set-Cookie"))
	return nil
}

func assertRefreshCookieSet(t *testing.T, cookie *http.Cookie, wantSecure bool, jwtSecret string) {
	t.Helper()
	if cookie.Value == "" {
		t.Fatal("expected non-empty refresh cookie value")
	}
	if cookie.Path != "/api/auth" {
		t.Fatalf("cookie.Path = %q, want %q", cookie.Path, "/api/auth")
	}
	if !cookie.HttpOnly {
		t.Fatal("expected cookie.HttpOnly = true")
	}
	if cookie.SameSite != http.SameSiteLaxMode {
		t.Fatalf("cookie.SameSite = %v, want SameSiteLaxMode", cookie.SameSite)
	}
	if cookie.Secure != wantSecure {
		t.Fatalf("cookie.Secure = %v, want %v", cookie.Secure, wantSecure)
	}
	if cookie.MaxAge != 7*24*3600 {
		t.Fatalf("cookie.MaxAge = %d, want %d", cookie.MaxAge, 7*24*3600)
	}
	claims, err := auth.ParseClaims(cookie.Value, jwtSecret)
	if err != nil {
		t.Fatalf("refresh cookie value is not valid JWT: %v", err)
	}
	if claims.TokenType != auth.TokenTypeRefresh {
		t.Fatalf("cookie JWT token_type = %q, want %q", claims.TokenType, auth.TokenTypeRefresh)
	}
}

func assertAccessTokenOnlyJSON(t *testing.T, body []byte, jwtSecret string) string {
	t.Helper()
	var raw map[string]any
	if err := json.Unmarshal(body, &raw); err != nil {
		t.Fatalf("unmarshal response JSON: %v (body=%s)", err, string(body))
	}
	if _, hasRefresh := raw["refresh_token"]; hasRefresh {
		t.Fatalf("response JSON must NOT contain refresh_token, got: %s", string(body))
	}
	accessToken, ok := raw["access_token"].(string)
	if !ok || accessToken == "" {
		t.Fatalf("expected non-empty access_token in JSON, got: %s", string(body))
	}
	claims, err := auth.ParseClaims(accessToken, jwtSecret)
	if err != nil {
		t.Fatalf("access_token is not valid JWT: %v", err)
	}
	if claims.TokenType != auth.TokenTypeAccess {
		t.Fatalf("access_token token_type = %q, want %q", claims.TokenType, auth.TokenTypeAccess)
	}
	return accessToken
}

func TestAuthConfig(t *testing.T) {
	for _, allow := range []bool{true, false} {
		t.Run(fmt.Sprintf("allow_self_register=%v", allow), func(t *testing.T) {
			e := echo.New()
			h := New(nil, &config.Config{AllowSelfRegister: allow}, nil, nil, nil)

			req := httptest.NewRequest(http.MethodGet, "/api/auth/config", nil)
			rec := httptest.NewRecorder()
			c := e.NewContext(req, rec)

			if err := h.AuthConfig(c); err != nil {
				t.Fatalf("AuthConfig returned error: %v", err)
			}
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
			}
			var resp map[string]bool
			if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if resp["allow_self_register"] != allow {
				t.Fatalf("allow_self_register = %v, want %v", resp["allow_self_register"], allow)
			}
		})
	}
}

func TestLogin_SetsHttpOnlyCookieAndOmitsRefreshTokenFromJSON(t *testing.T) {
	const jwtSecret = "unit-test-jwt-secret"
	userID := uuid.New()
	hashed, err := auth.HashPassword("s3cret!")
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}
	stubUser := sqlc.User{
		ID:             userID,
		Username:       "alice",
		HashedPassword: hashed,
		Role:           "player",
		CreatedAt:      time.Now().UTC(),
	}

	for _, secure := range []bool{true, false} {
		t.Run(fmt.Sprintf("CookieSecure=%v", secure), func(t *testing.T) {
			d := newStubDB(t, func(query string, _ []driver.NamedValue) ([]string, [][]driver.Value, error) {
				if strings.Contains(query, "FROM users WHERE username") {
					return userRowCols, [][]driver.Value{userRowValues(stubUser)}, nil
				}
				return nil, nil, fmt.Errorf("unexpected query: %s", query)
			})
			h := New(d, &config.Config{
				JWTSecret:        jwtSecret,
				JWTExpireMinutes: 60,
				CookieSecure:     secure,
			}, nil, nil, nil)

			e := echo.New()
			req := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(`{"username":"alice","password":"s3cret!"}`))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()

			if err := h.Login(e.NewContext(req, rec)); err != nil {
				t.Fatalf("Login returned error: %v", err)
			}
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
			}
			assertAccessTokenOnlyJSON(t, rec.Body.Bytes(), jwtSecret)
			cookie := findCookie(t, rec, RefreshTokenCookieName)
			assertRefreshCookieSet(t, cookie, secure, jwtSecret)
		})
	}
}

func TestRegister_SetsHttpOnlyCookieAndOmitsRefreshTokenFromJSON(t *testing.T) {
	const jwtSecret = "unit-test-jwt-secret"
	userID := uuid.New()

	d := newStubDB(t, func(query string, args []driver.NamedValue) ([]string, [][]driver.Value, error) {
		if strings.Contains(query, "INSERT INTO users") {
			u := sqlc.User{
				ID:             userID,
				Username:       args[0].Value.(string),
				HashedPassword: args[1].Value.(string),
				Role:           "player",
				CreatedAt:      time.Now().UTC(),
			}
			return userRowCols, [][]driver.Value{userRowValues(u)}, nil
		}
		return nil, nil, fmt.Errorf("unexpected query: %s", query)
	})
	h := New(d, &config.Config{
		JWTSecret:         jwtSecret,
		JWTExpireMinutes:  60,
		AllowSelfRegister: true,
		CookieSecure:      true,
	}, nil, nil, nil)

	e := echo.New()
	req := httptest.NewRequest(http.MethodPost, "/api/auth/register", strings.NewReader(`{"username":"bob","password":"password123"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()

	if err := h.Register(e.NewContext(req, rec)); err != nil {
		t.Fatalf("Register returned error: %v", err)
	}
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusCreated)
	}
	assertAccessTokenOnlyJSON(t, rec.Body.Bytes(), jwtSecret)
	cookie := findCookie(t, rec, RefreshTokenCookieName)
	assertRefreshCookieSet(t, cookie, true, jwtSecret)
}

func TestRegister_AdminHostBlockedEvenWhenAllowSelfRegisterTrue(t *testing.T) {
	const jwtSecret = "unit-test-jwt-secret"
	userID := uuid.New()

	d := newStubDB(t, func(query string, args []driver.NamedValue) ([]string, [][]driver.Value, error) {
		if strings.Contains(query, "INSERT INTO users") {
			u := sqlc.User{
				ID:             userID,
				Username:       args[0].Value.(string),
				HashedPassword: args[1].Value.(string),
				Role:           "player",
				CreatedAt:      time.Now().UTC(),
			}
			return userRowCols, [][]driver.Value{userRowValues(u)}, nil
		}
		return nil, nil, fmt.Errorf("unexpected query: %s", query)
	})
	h := New(d, &config.Config{
		AdminHost:         "admin.example.org",
		JWTSecret:         jwtSecret,
		JWTExpireMinutes:  60,
		AllowSelfRegister: true,
		CookieSecure:      true,
	}, nil, nil, nil)
	e := echo.New()

	t.Run("admin host returns 403 and sets no cookie", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/auth/register", strings.NewReader(`{"username":"bob","password":"password1234"}`))
		req.Host = "ADMIN.EXAMPLE.ORG:443"
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()

		err := h.Register(e.NewContext(req, rec))
		var httpErr *echo.HTTPError
		if !errors.As(err, &httpErr) || httpErr.Code != http.StatusForbidden {
			t.Fatalf("expected 403 Forbidden on admin host, got %v", err)
		}
		if len(rec.Header().Values("Set-Cookie")) != 0 {
			t.Fatalf("must not set refresh cookie on 403, got %v", rec.Header().Values("Set-Cookie"))
		}
	})

	t.Run("portal host still allows self registration when AllowSelfRegister=true", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/auth/register", strings.NewReader(`{"username":"bob","password":"password1234"}`))
		req.Host = "portal.example.org"
		req.Header.Set("X-Forwarded-Host", "admin.example.org")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()

		if err := h.Register(e.NewContext(req, rec)); err != nil {
			t.Fatalf("expected portal host Register to succeed, got %v", err)
		}
		if rec.Code != http.StatusCreated {
			t.Fatalf("status = %d, want 201", rec.Code)
		}
		assertAccessTokenOnlyJSON(t, rec.Body.Bytes(), jwtSecret)
		assertRefreshCookieSet(t, findCookie(t, rec, RefreshTokenCookieName), true, jwtSecret)
	})
}

func TestLogout_ClearsRefreshCookie(t *testing.T) {
	for _, secure := range []bool{true, false} {
		t.Run(fmt.Sprintf("CookieSecure=%v", secure), func(t *testing.T) {
			e := echo.New()
			h := New(nil, &config.Config{CookieSecure: secure}, nil, nil, nil)

			req := httptest.NewRequest(http.MethodPost, "/api/auth/logout", nil)
			rec := httptest.NewRecorder()
			if err := h.Logout(e.NewContext(req, rec)); err != nil {
				t.Fatalf("Logout returned error: %v", err)
			}
			if rec.Code != http.StatusNoContent {
				t.Fatalf("status = %d, want %d", rec.Code, http.StatusNoContent)
			}

			cookie := findCookie(t, rec, RefreshTokenCookieName)
			if cookie.Value != "" {
				t.Fatalf("expected empty cookie value on clear, got %q", cookie.Value)
			}
			if cookie.MaxAge != -1 {
				t.Fatalf("expected cookie.MaxAge = -1 on clear, got %d", cookie.MaxAge)
			}
			if cookie.Path != "/api/auth" {
				t.Fatalf("cookie.Path = %q, want %q", cookie.Path, "/api/auth")
			}
			if !cookie.HttpOnly {
				t.Fatal("expected cookie.HttpOnly = true")
			}
			if cookie.SameSite != http.SameSiteLaxMode {
				t.Fatalf("cookie.SameSite = %v, want SameSiteLaxMode", cookie.SameSite)
			}
			if cookie.Secure != secure {
				t.Fatalf("cookie.Secure = %v, want %v", cookie.Secure, secure)
			}
		})
	}
}

func TestRefresh_CookieFirstAndJSONBodyFallback(t *testing.T) {
	const jwtSecret = "unit-test-jwt-secret"
	userID := uuid.New()
	stubUser := sqlc.User{
		ID:        userID,
		Username:  "carol",
		Role:      "author",
		CreatedAt: time.Now().UTC(),
	}
	pair, err := auth.IssueTokenPair(userID.String(), "player", jwtSecret, 60)
	if err != nil {
		t.Fatalf("issue token pair: %v", err)
	}

	d := newStubDB(t, func(query string, _ []driver.NamedValue) ([]string, [][]driver.Value, error) {
		if strings.Contains(query, "FROM users WHERE id") {
			return userRowCols, [][]driver.Value{userRowValues(stubUser)}, nil
		}
		return nil, nil, fmt.Errorf("unexpected query: %s", query)
	})
	h := New(d, &config.Config{
		JWTSecret:        jwtSecret,
		JWTExpireMinutes: 60,
		CookieSecure:     true,
	}, nil, nil, nil)
	e := echo.New()

	t.Run("reads refresh token from cookie and rotates cookie", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/auth/refresh", nil)
		req.AddCookie(&http.Cookie{Name: RefreshTokenCookieName, Value: pair.RefreshToken})
		rec := httptest.NewRecorder()

		if err := h.Refresh(e.NewContext(req, rec)); err != nil {
			t.Fatalf("Refresh returned error: %v", err)
		}
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
		}
		access := assertAccessTokenOnlyJSON(t, rec.Body.Bytes(), jwtSecret)
		claims, _ := auth.ParseClaims(access, jwtSecret)
		if claims.Role != "author" {
			t.Fatalf("expected refreshed role from DB %q, got %q", "author", claims.Role)
		}
		assertRefreshCookieSet(t, findCookie(t, rec, RefreshTokenCookieName), true, jwtSecret)
	})

	t.Run("falls back to JSON body when cookie is absent", func(t *testing.T) {
		body := fmt.Sprintf(`{"refresh_token":%q}`, pair.RefreshToken)
		req := httptest.NewRequest(http.MethodPost, "/api/auth/refresh", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()

		if err := h.Refresh(e.NewContext(req, rec)); err != nil {
			t.Fatalf("Refresh fallback returned error: %v", err)
		}
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
		}
		assertAccessTokenOnlyJSON(t, rec.Body.Bytes(), jwtSecret)
		assertRefreshCookieSet(t, findCookie(t, rec, RefreshTokenCookieName), true, jwtSecret)
	})

	t.Run("falls back to JSON body when cookie value is empty", func(t *testing.T) {
		body := fmt.Sprintf(`{"refresh_token":%q}`, pair.RefreshToken)
		req := httptest.NewRequest(http.MethodPost, "/api/auth/refresh", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.AddCookie(&http.Cookie{Name: RefreshTokenCookieName, Value: ""})
		rec := httptest.NewRecorder()

		if err := h.Refresh(e.NewContext(req, rec)); err != nil {
			t.Fatalf("Refresh empty-cookie fallback returned error: %v", err)
		}
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
		}
		assertAccessTokenOnlyJSON(t, rec.Body.Bytes(), jwtSecret)
	})

	t.Run("cookie takes priority over JSON body even if cookie token is invalid", func(t *testing.T) {
		body := fmt.Sprintf(`{"refresh_token":%q}`, pair.RefreshToken)
		req := httptest.NewRequest(http.MethodPost, "/api/auth/refresh", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.AddCookie(&http.Cookie{Name: RefreshTokenCookieName, Value: "invalid-cookie-token"})
		rec := httptest.NewRecorder()

		err := h.Refresh(e.NewContext(req, rec))
		var httpErr *echo.HTTPError
		if !errors.As(err, &httpErr) || httpErr.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401 Unauthorized, got %v", err)
		}
	})

	t.Run("returns 401 when both cookie and body are empty", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/auth/refresh", nil)
		rec := httptest.NewRecorder()

		err := h.Refresh(e.NewContext(req, rec))
		var httpErr *echo.HTTPError
		if !errors.As(err, &httpErr) || httpErr.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401 Unauthorized, got %v", err)
		}
	})
}

func TestSSOCTFd_NonceReplayAndFailClosed(t *testing.T) {
	const (
		jwtSecret = "unit-test-jwt-secret"
		ssoSecret = "unit-test-ctfd-sso-secret"
		nonce     = "0123456789abcdef0123456789abcdef"
		maxSkew   = 120
	)

	userID := uuid.New()
	stubUser := sqlc.User{
		ID:         userID,
		Username:   "ctfd_alice",
		Role:       "player",
		CreatedAt:  time.Now().UTC(),
		CtfdUserID: sql.NullInt64{Int64: 42, Valid: true},
	}

	makeDB := func(t *testing.T) *db.DB {
		t.Helper()
		return newStubDB(t, func(query string, _ []driver.NamedValue) ([]string, [][]driver.Value, error) {
			if strings.Contains(query, "WHERE ctfd_user_id") {
				return userRowCols, [][]driver.Value{userRowValues(stubUser)}, nil
			}
			return nil, nil, fmt.Errorf("unexpected query: %s", query)
		})
	}

	makeCfg := func() *config.Config {
		return &config.Config{
			JWTSecret:             jwtSecret,
			JWTExpireMinutes:      60,
			CookieSecure:          true,
			CTFdSSOSecret:         ssoSecret,
			CTFdSSOMaxSkewSeconds: maxSkew,
		}
	}

	makeSignedBody := func(ts int64, n string) string {
		sig := signSSOPayload(ssoSecret, 42, "ctfd_alice", ts, n)
		return fmt.Sprintf(`{"ctfd_user_id":42,"username":"ctfd_alice","timestamp":%d,"nonce":%q,"signature":%q}`, ts, n, sig)
	}

	t.Run("first use succeeds with cookie and second use with same nonce returns 401", func(t *testing.T) {
		store := &stubNonceStore{}
		h := New(makeDB(t), makeCfg(), nil, nil, store)
		e := echo.New()

		ts := time.Now().Unix()
		body := makeSignedBody(ts, nonce)

		// First attempt -> 200 OK
		req1 := httptest.NewRequest(http.MethodPost, "/api/auth/sso/ctfd", strings.NewReader(body))
		req1.Header.Set("Content-Type", "application/json")
		rec1 := httptest.NewRecorder()
		if err := h.SSOCTFd(e.NewContext(req1, rec1)); err != nil {
			t.Fatalf("first SSOCTFd returned error: %v", err)
		}
		if rec1.Code != http.StatusOK {
			t.Fatalf("first status = %d, want %d", rec1.Code, http.StatusOK)
		}
		assertAccessTokenOnlyJSON(t, rec1.Body.Bytes(), jwtSecret)
		assertRefreshCookieSet(t, findCookie(t, rec1, RefreshTokenCookieName), true, jwtSecret)

		wantTTL := time.Duration(maxSkew*2+60) * time.Second
		if store.lastTTL != wantTTL {
			t.Fatalf("nonce TTL = %v, want %v", store.lastTTL, wantTTL)
		}

		// Replay attempt -> 401 Unauthorized ("sso nonce already used")
		req2 := httptest.NewRequest(http.MethodPost, "/api/auth/sso/ctfd", strings.NewReader(body))
		req2.Header.Set("Content-Type", "application/json")
		rec2 := httptest.NewRecorder()
		err := h.SSOCTFd(e.NewContext(req2, rec2))
		var httpErr *echo.HTTPError
		if !errors.As(err, &httpErr) || httpErr.Code != http.StatusUnauthorized {
			t.Fatalf("replay expected 401 Unauthorized, got %v", err)
		}
		if msg, _ := httpErr.Message.(string); msg != "sso nonce already used" {
			t.Fatalf("replay error message = %q, want %q", msg, "sso nonce already used")
		}
	})

	t.Run("missing or short nonce returns 400", func(t *testing.T) {
		store := &stubNonceStore{}
		h := New(makeDB(t), makeCfg(), nil, nil, store)
		e := echo.New()
		ts := time.Now().Unix()

		for _, badNonce := range []string{"", "short15chars___", "                "} {
			req := httptest.NewRequest(http.MethodPost, "/api/auth/sso/ctfd", strings.NewReader(makeSignedBody(ts, badNonce)))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()

			err := h.SSOCTFd(e.NewContext(req, rec))
			var httpErr *echo.HTTPError
			if !errors.As(err, &httpErr) || httpErr.Code != http.StatusBadRequest {
				t.Fatalf("nonce %q: expected 400 BadRequest, got %v", badNonce, err)
			}
		}
		if store.calls != 0 {
			t.Fatalf("expected NonceStore not to be called on 400, got %d calls", store.calls)
		}
	})

	t.Run("invalid signature returns 401 without touching NonceStore", func(t *testing.T) {
		store := &stubNonceStore{}
		h := New(makeDB(t), makeCfg(), nil, nil, store)
		e := echo.New()
		ts := time.Now().Unix()

		// Legacy signature format without :nonce must fail verification
		mac := hmac.New(sha256.New, []byte(ssoSecret))
		mac.Write([]byte(fmt.Sprintf("%d:%s:%d", 42, "ctfd_alice", ts)))
		legacySig := hex.EncodeToString(mac.Sum(nil))
		body := fmt.Sprintf(`{"ctfd_user_id":42,"username":"ctfd_alice","timestamp":%d,"nonce":%q,"signature":%q}`, ts, nonce, legacySig)

		req := httptest.NewRequest(http.MethodPost, "/api/auth/sso/ctfd", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()

		err := h.SSOCTFd(e.NewContext(req, rec))
		var httpErr *echo.HTTPError
		if !errors.As(err, &httpErr) || httpErr.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401 Unauthorized, got %v", err)
		}
		if store.calls != 0 {
			t.Fatalf("expected NonceStore not to be called on bad signature, got %d calls", store.calls)
		}
	})

	t.Run("nil NonceStore fails closed with 503", func(t *testing.T) {
		h := New(makeDB(t), makeCfg(), nil, nil, nil)
		e := echo.New()
		ts := time.Now().Unix()

		req := httptest.NewRequest(http.MethodPost, "/api/auth/sso/ctfd", strings.NewReader(makeSignedBody(ts, nonce)))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()

		err := h.SSOCTFd(e.NewContext(req, rec))
		var httpErr *echo.HTTPError
		if !errors.As(err, &httpErr) || httpErr.Code != http.StatusServiceUnavailable {
			t.Fatalf("expected 503 ServiceUnavailable when NonceStore is nil, got %v", err)
		}
	})

	t.Run("NonceStore error fails closed with 503", func(t *testing.T) {
		store := &stubNonceStore{err: errors.New("redis unavailable")}
		h := New(makeDB(t), makeCfg(), nil, nil, store)
		e := echo.New()
		ts := time.Now().Unix()

		req := httptest.NewRequest(http.MethodPost, "/api/auth/sso/ctfd", strings.NewReader(makeSignedBody(ts, nonce)))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()

		err := h.SSOCTFd(e.NewContext(req, rec))
		var httpErr *echo.HTTPError
		if !errors.As(err, &httpErr) || httpErr.Code != http.StatusServiceUnavailable {
			t.Fatalf("expected 503 ServiceUnavailable on NonceStore error, got %v", err)
		}
	})
}

func TestAuthConfig_AdminHostSeparation(t *testing.T) {
	tests := []struct {
		name              string
		adminHost         string
		allowSelfRegister bool
		reqHost           string
		xForwardedHost    string
		wantSelfRegister  bool
		wantPasswordLogin bool
		wantIsAdminHost   bool
	}{
		{
			name:              "empty ADMIN_HOST preserves local single-host behavior (self register true)",
			adminHost:         "",
			allowSelfRegister: true,
			reqHost:           "localhost:8080",
			wantSelfRegister:  true,
			wantPasswordLogin: true,
			wantIsAdminHost:   true,
		},
		{
			name:              "empty ADMIN_HOST preserves local single-host behavior (self register false)",
			adminHost:         "",
			allowSelfRegister: false,
			reqHost:           "localhost:8080",
			wantSelfRegister:  false,
			wantPasswordLogin: true,
			wantIsAdminHost:   true,
		},
		{
			name:              "admin host enables password login and disables self register even if AllowSelfRegister=true",
			adminHost:         "admin.example.org",
			allowSelfRegister: true,
			reqHost:           "ADMIN.EXAMPLE.ORG:443",
			wantSelfRegister:  false,
			wantPasswordLogin: true,
			wantIsAdminHost:   true,
		},
		{
			name:              "portal host disables password login and ignores spoofed X-Forwarded-Host",
			adminHost:         "admin.example.org",
			allowSelfRegister: false,
			reqHost:           "portal.example.org",
			xForwardedHost:    "admin.example.org",
			wantSelfRegister:  false,
			wantPasswordLogin: false,
			wantIsAdminHost:   false,
		},
		{
			name:              "portal host reflects AllowSelfRegister=true",
			adminHost:         "admin.example.org",
			allowSelfRegister: true,
			reqHost:           "portal.example.org:443",
			wantSelfRegister:  true,
			wantPasswordLogin: false,
			wantIsAdminHost:   false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := echo.New()
			h := New(nil, &config.Config{
				AdminHost:         tc.adminHost,
				AllowSelfRegister: tc.allowSelfRegister,
			}, nil, nil, nil)

			req := httptest.NewRequest(http.MethodGet, "/api/auth/config", nil)
			req.Host = tc.reqHost
			if tc.xForwardedHost != "" {
				req.Header.Set("X-Forwarded-Host", tc.xForwardedHost)
			}
			rec := httptest.NewRecorder()

			if err := h.AuthConfig(e.NewContext(req, rec)); err != nil {
				t.Fatalf("AuthConfig error: %v", err)
			}
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200", rec.Code)
			}

			var resp authConfigResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if resp.AllowSelfRegister != tc.wantSelfRegister ||
				resp.AllowPasswordLogin != tc.wantPasswordLogin ||
				resp.IsAdminHost != tc.wantIsAdminHost {
				t.Fatalf("got %+v, want {AllowSelfRegister:%v AllowPasswordLogin:%v IsAdminHost:%v}",
					resp, tc.wantSelfRegister, tc.wantPasswordLogin, tc.wantIsAdminHost)
			}
		})
	}
}

func TestLogin_AdminHostRoleEnforcement(t *testing.T) {
	const jwtSecret = "unit-test-jwt-secret"
	hashed, err := auth.HashPassword("correct-horse-battery")
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}

	users := map[string]sqlc.User{
		"admin1":  {ID: uuid.New(), Username: "admin1", HashedPassword: hashed, Role: "admin", CreatedAt: time.Now().UTC()},
		"author1": {ID: uuid.New(), Username: "author1", HashedPassword: hashed, Role: "author", CreatedAt: time.Now().UTC()},
		"player1": {ID: uuid.New(), Username: "player1", HashedPassword: hashed, Role: "player", CreatedAt: time.Now().UTC()},
	}

	d := newStubDB(t, func(query string, args []driver.NamedValue) ([]string, [][]driver.Value, error) {
		if strings.Contains(query, "FROM users WHERE username") {
			u, ok := users[args[0].Value.(string)]
			if !ok {
				return userRowCols, nil, nil
			}
			return userRowCols, [][]driver.Value{userRowValues(u)}, nil
		}
		return nil, nil, fmt.Errorf("unexpected query: %s", query)
	})
	h := New(d, &config.Config{
		AdminHost:        "admin.example.org",
		JWTSecret:        jwtSecret,
		JWTExpireMinutes: 60,
		CookieSecure:     true,
	}, nil, nil, nil)
	e := echo.New()

	for _, allowed := range []string{"admin1", "author1"} {
		t.Run("allows "+allowed+" on admin host", func(t *testing.T) {
			body := fmt.Sprintf(`{"username":%q,"password":"correct-horse-battery"}`, allowed)
			req := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(body))
			req.Host = "admin.example.org"
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()

			if err := h.Login(e.NewContext(req, rec)); err != nil {
				t.Fatalf("Login(%s) error: %v", allowed, err)
			}
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200", rec.Code)
			}
			assertAccessTokenOnlyJSON(t, rec.Body.Bytes(), jwtSecret)
			assertRefreshCookieSet(t, findCookie(t, rec, RefreshTokenCookieName), true, jwtSecret)
		})
	}

	t.Run("rejects player with correct password as 403 without setting cookie", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(`{"username":"player1","password":"correct-horse-battery"}`))
		req.Host = "admin.example.org"
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()

		err := h.Login(e.NewContext(req, rec))
		var httpErr *echo.HTTPError
		if !errors.As(err, &httpErr) || httpErr.Code != http.StatusForbidden {
			t.Fatalf("expected 403 Forbidden, got %v", err)
		}
		if len(rec.Header().Values("Set-Cookie")) != 0 {
			t.Fatalf("must not set refresh cookie on 403, got %v", rec.Header().Values("Set-Cookie"))
		}
	})

	t.Run("rejects player with wrong password as 401 (does not leak existence/role)", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(`{"username":"player1","password":"wrong-password"}`))
		req.Host = "admin.example.org"
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()

		err := h.Login(e.NewContext(req, rec))
		var httpErr *echo.HTTPError
		if !errors.As(err, &httpErr) || httpErr.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401 Unauthorized, got %v", err)
		}
	})
}

func TestSSOCTFd_AdminHostAndPrivilegedRoleRejection(t *testing.T) {
	const (
		jwtSecret = "unit-test-jwt-secret"
		ssoSecret = "unit-test-ctfd-sso-secret"
		maxSkew   = 120
	)

	makeSignedBody := func(id int64, username string, n string) string {
		ts := time.Now().Unix()
		sig := signSSOPayload(ssoSecret, id, username, ts, n)
		return fmt.Sprintf(`{"ctfd_user_id":%d,"username":%q,"timestamp":%d,"nonce":%q,"signature":%q}`, id, username, ts, n, sig)
	}

	t.Run("returns 404 on admin host without touching NonceStore", func(t *testing.T) {
		store := &stubNonceStore{}
		h := New(nil, &config.Config{
			AdminHost:             "admin.example.org",
			JWTSecret:             jwtSecret,
			JWTExpireMinutes:      60,
			CTFdSSOSecret:         ssoSecret,
			CTFdSSOMaxSkewSeconds: maxSkew,
		}, nil, nil, store)
		e := echo.New()

		req := httptest.NewRequest(http.MethodPost, "/api/auth/sso/ctfd", strings.NewReader(makeSignedBody(10, "player1", "nonce0123456789abcdef01")))
		req.Host = "ADMIN.EXAMPLE.ORG:443"
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()

		err := h.SSOCTFd(e.NewContext(req, rec))
		var httpErr *echo.HTTPError
		if !errors.As(err, &httpErr) || httpErr.Code != http.StatusNotFound {
			t.Fatalf("expected 404 NotFound on admin host, got %v", err)
		}
		if store.calls != 0 {
			t.Fatalf("expected NonceStore not to be called on admin host 404, got %d calls", store.calls)
		}
	})

	for _, adminHost := range []string{"", "admin.example.org"} {
		for _, role := range []string{"admin", "author"} {
			t.Run(fmt.Sprintf("rejects %s role via SSO with 403 (AdminHost=%q)", role, adminHost), func(t *testing.T) {
				stubUser := sqlc.User{
					ID:         uuid.New(),
					Username:   "staff_" + role,
					Role:       role,
					CreatedAt:  time.Now().UTC(),
					CtfdUserID: sql.NullInt64{Int64: 99, Valid: true},
				}
				d := newStubDB(t, func(query string, _ []driver.NamedValue) ([]string, [][]driver.Value, error) {
					if strings.Contains(query, "WHERE ctfd_user_id") {
						return userRowCols, [][]driver.Value{userRowValues(stubUser)}, nil
					}
					return nil, nil, fmt.Errorf("unexpected query: %s", query)
				})
				store := &stubNonceStore{}
				h := New(d, &config.Config{
					AdminHost:             adminHost,
					JWTSecret:             jwtSecret,
					JWTExpireMinutes:      60,
					CookieSecure:          true,
					CTFdSSOSecret:         ssoSecret,
					CTFdSSOMaxSkewSeconds: maxSkew,
				}, nil, nil, store)
				e := echo.New()

				req := httptest.NewRequest(http.MethodPost, "/api/auth/sso/ctfd", strings.NewReader(makeSignedBody(99, stubUser.Username, "nonce9876543210fedcba99")))
				req.Host = "portal.example.org"
				req.Header.Set("Content-Type", "application/json")
				rec := httptest.NewRecorder()

				err := h.SSOCTFd(e.NewContext(req, rec))
				var httpErr *echo.HTTPError
				if !errors.As(err, &httpErr) || httpErr.Code != http.StatusForbidden {
					t.Fatalf("expected 403 Forbidden for %s, got %v", role, err)
				}
				if len(rec.Header().Values("Set-Cookie")) != 0 {
					t.Fatalf("must not set refresh cookie on 403, got %v", rec.Header().Values("Set-Cookie"))
				}
				if rec.Body.Len() != 0 {
					t.Fatalf("must not write access token on 403, got %q", rec.Body.String())
				}
			})
		}
	}

	t.Run("allows player on portal host even with spoofed X-Forwarded-Host", func(t *testing.T) {
		stubUser := sqlc.User{
			ID:         uuid.New(),
			Username:   "ctfd_player",
			Role:       "player",
			CreatedAt:  time.Now().UTC(),
			CtfdUserID: sql.NullInt64{Int64: 55, Valid: true},
		}
		d := newStubDB(t, func(query string, _ []driver.NamedValue) ([]string, [][]driver.Value, error) {
			if strings.Contains(query, "WHERE ctfd_user_id") {
				return userRowCols, [][]driver.Value{userRowValues(stubUser)}, nil
			}
			return nil, nil, fmt.Errorf("unexpected query: %s", query)
		})
		store := &stubNonceStore{}
		h := New(d, &config.Config{
			AdminHost:             "admin.example.org",
			JWTSecret:             jwtSecret,
			JWTExpireMinutes:      60,
			CookieSecure:          true,
			CTFdSSOSecret:         ssoSecret,
			CTFdSSOMaxSkewSeconds: maxSkew,
		}, nil, nil, store)
		e := echo.New()

		req := httptest.NewRequest(http.MethodPost, "/api/auth/sso/ctfd", strings.NewReader(makeSignedBody(55, "ctfd_player", "nonce555555555555555555")))
		req.Host = "portal.example.org"
		req.Header.Set("X-Forwarded-Host", "admin.example.org")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()

		if err := h.SSOCTFd(e.NewContext(req, rec)); err != nil {
			t.Fatalf("expected player SSO on portal host to succeed, got %v", err)
		}
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		assertAccessTokenOnlyJSON(t, rec.Body.Bytes(), jwtSecret)
		assertRefreshCookieSet(t, findCookie(t, rec, RefreshTokenCookieName), true, jwtSecret)
	})
}

func TestRefresh_SymmetricAdminHostGuard(t *testing.T) {
	const jwtSecret = "unit-test-jwt-secret"

	tests := []struct {
		name           string
		reqHost        string
		xForwardedHost string
		dbRole         string
		wantStatus     int
	}{
		{
			name:       "portal host rejects admin and clears cookie",
			reqHost:    "portal.example.org",
			dbRole:     "admin",
			wantStatus: http.StatusForbidden,
		},
		{
			name:       "portal host rejects author and clears cookie",
			reqHost:    "portal.example.org:443",
			dbRole:     "author",
			wantStatus: http.StatusForbidden,
		},
		{
			name:           "portal host with spoofed X-Forwarded-Host still rejects admin and clears cookie",
			reqHost:        "portal.example.org",
			xForwardedHost: "admin.example.org",
			dbRole:         "admin",
			wantStatus:     http.StatusForbidden,
		},
		{
			name:       "portal host allows player",
			reqHost:    "portal.example.org",
			dbRole:     "player",
			wantStatus: http.StatusOK,
		},
		{
			name:       "admin host rejects demoted player and clears cookie",
			reqHost:    "admin.example.org",
			dbRole:     "player",
			wantStatus: http.StatusForbidden,
		},
		{
			name:       "admin host (mixed case + port) rejects demoted player and clears cookie",
			reqHost:    "ADMIN.EXAMPLE.ORG:8443",
			dbRole:     "player",
			wantStatus: http.StatusForbidden,
		},
		{
			name:       "admin host allows admin",
			reqHost:    "admin.example.org",
			dbRole:     "admin",
			wantStatus: http.StatusOK,
		},
		{
			name:       "admin host allows author",
			reqHost:    "admin.example.org",
			dbRole:     "author",
			wantStatus: http.StatusOK,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			userID := uuid.New()
			stubUser := sqlc.User{
				ID:        userID,
				Username:  "user_" + tc.dbRole,
				Role:      tc.dbRole,
				CreatedAt: time.Now().UTC(),
			}
			pair, err := auth.IssueTokenPair(userID.String(), "player", jwtSecret, 60)
			if err != nil {
				t.Fatalf("issue token pair: %v", err)
			}

			d := newStubDB(t, func(query string, _ []driver.NamedValue) ([]string, [][]driver.Value, error) {
				if strings.Contains(query, "FROM users WHERE id") {
					return userRowCols, [][]driver.Value{userRowValues(stubUser)}, nil
				}
				return nil, nil, fmt.Errorf("unexpected query: %s", query)
			})
			h := New(d, &config.Config{
				AdminHost:        "admin.example.org",
				JWTSecret:        jwtSecret,
				JWTExpireMinutes: 60,
				CookieSecure:     true,
			}, nil, nil, nil)
			e := echo.New()

			req := httptest.NewRequest(http.MethodPost, "/api/auth/refresh", nil)
			req.Host = tc.reqHost
			if tc.xForwardedHost != "" {
				req.Header.Set("X-Forwarded-Host", tc.xForwardedHost)
			}
			req.AddCookie(&http.Cookie{Name: RefreshTokenCookieName, Value: pair.RefreshToken})
			rec := httptest.NewRecorder()

			err = h.Refresh(e.NewContext(req, rec))
			if tc.wantStatus == http.StatusOK {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if rec.Code != http.StatusOK {
					t.Fatalf("status = %d, want 200", rec.Code)
				}
				assertAccessTokenOnlyJSON(t, rec.Body.Bytes(), jwtSecret)
				assertRefreshCookieSet(t, findCookie(t, rec, RefreshTokenCookieName), true, jwtSecret)
				return
			}

			var httpErr *echo.HTTPError
			if !errors.As(err, &httpErr) || httpErr.Code != tc.wantStatus {
				t.Fatalf("expected status %d, got err=%v", tc.wantStatus, err)
			}
			cleared := findCookie(t, rec, RefreshTokenCookieName)
			if cleared.Value != "" || cleared.MaxAge != -1 || !cleared.HttpOnly || cleared.Path != "/api/auth" {
				t.Fatalf("expected cleared refresh cookie on 403, got %+v", cleared)
			}
		})
	}
}
