package router

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/sunak-tech/CTFbasis/api/internal/auth"
	"github.com/sunak-tech/CTFbasis/api/internal/config"
	"github.com/sunak-tech/CTFbasis/api/internal/handler"
)

func TestHealthRoute(t *testing.T) {
	e, _ := New(&config.Config{
		AllowedOrigins: []string{"http://localhost:5173"},
		JWTSecret:      "test-secret",
		JWTAlgorithm:   "HS256",
	}, nil) // DB は /health では不要なので nil を渡す

	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, rec.Code)
	}

	expectedBody := "{\"status\":\"ok\"}\n"
	if rec.Body.String() != expectedBody {
		t.Fatalf("expected body %q, got %q", expectedBody, rec.Body.String())
	}
}

// testConfig は admin ルートのゲートテストで共通利用する設定。
// DB を必要としない401/403の短絡経路のみを検証するため db.DB は nil のまま。
func testConfig() *config.Config {
	return &config.Config{
		AllowedOrigins: []string{"http://localhost:5173"},
		JWTSecret:      "test-secret",
		JWTAlgorithm:   "HS256",
	}
}

func TestAdminRoutesRequireAuth(t *testing.T) {
	e, _ := New(testConfig(), nil)

	adminRoutes := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/admin/instances"},
		{http.MethodDelete, "/api/admin/instances/11111111-1111-1111-1111-111111111111"},
		{http.MethodGet, "/api/admin/users"},
		{http.MethodPost, "/api/admin/cleanup"},
		{http.MethodGet, "/api/admin/stats"},
	}

	for _, route := range adminRoutes {
		t.Run(route.method+" "+route.path+" without token", func(t *testing.T) {
			req := httptest.NewRequest(route.method, route.path, nil)
			rec := httptest.NewRecorder()
			e.ServeHTTP(rec, req)

			// echo-jwt/v4 はトークン自体が無い場合デフォルトで400
			// ("missing or malformed jwt") を返す（401ではない）。
			// この既定動作は他の保護ルートとも共通で、今回変更していない。
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("expected status %d, got %d", http.StatusBadRequest, rec.Code)
			}
		})
	}
}

func TestAdminRoutesRequireAdminRole(t *testing.T) {
	e, _ := New(testConfig(), nil)

	pair, err := auth.IssueTokenPair("00000000-0000-0000-0000-000000000001", "player", "test-secret", 60)
	if err != nil {
		t.Fatalf("issue token pair: %v", err)
	}

	adminRoutes := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/admin/instances"},
		{http.MethodDelete, "/api/admin/instances/11111111-1111-1111-1111-111111111111"},
		{http.MethodGet, "/api/admin/users"},
		{http.MethodPost, "/api/admin/cleanup"},
		{http.MethodGet, "/api/admin/stats"},
	}

	for _, route := range adminRoutes {
		t.Run(route.method+" "+route.path+" as player", func(t *testing.T) {
			req := httptest.NewRequest(route.method, route.path, nil)
			req.Header.Set("Authorization", "Bearer "+pair.AccessToken)
			rec := httptest.NewRecorder()
			e.ServeHTTP(rec, req)

			if rec.Code != http.StatusForbidden {
				t.Fatalf("expected status %d, got %d", http.StatusForbidden, rec.Code)
			}
		})
	}
}

func TestChallengeMutationRoutesRequireAuthorOrAdminRole(t *testing.T) {
	e, _ := New(testConfig(), nil)

	playerPair, err := auth.IssueTokenPair("00000000-0000-0000-0000-000000000001", "player", "test-secret", 60)
	if err != nil {
		t.Fatalf("issue player token: %v", err)
	}
	authorPair, err := auth.IssueTokenPair("00000000-0000-0000-0000-000000000002", "author", "test-secret", 60)
	if err != nil {
		t.Fatalf("issue author token: %v", err)
	}
	adminPair, err := auth.IssueTokenPair("00000000-0000-0000-0000-000000000003", "admin", "test-secret", 60)
	if err != nil {
		t.Fatalf("issue admin token: %v", err)
	}

	const sampleID = "11111111-1111-1111-1111-111111111111"
	mutationRoutes := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/author/challenges"},
		{http.MethodPost, "/api/challenges"},
		{http.MethodPatch, "/api/challenges/" + sampleID},
		{http.MethodDelete, "/api/challenges/" + sampleID},
		{http.MethodPost, "/api/challenges/" + sampleID + "/publish"},
		{http.MethodPost, "/api/challenges/" + sampleID + "/unpublish"},
		{http.MethodPost, "/api/challenges/" + sampleID + "/artifact"},
	}

	for _, route := range mutationRoutes {
		t.Run("player forbidden on "+route.method+" "+route.path, func(t *testing.T) {
			req := httptest.NewRequest(route.method, route.path, strings.NewReader("{}"))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Authorization", "Bearer "+playerPair.AccessToken)
			rec := httptest.NewRecorder()
			e.ServeHTTP(rec, req)

			if rec.Code != http.StatusForbidden {
				t.Fatalf("expected status %d, got %d (body=%s)", http.StatusForbidden, rec.Code, rec.Body.String())
			}
		})
	}

	// Verify player can still pass auth/role checks on player-accessible read route.
	t.Run("player allowed on GET /api/challenges/:id", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/challenges/not-a-uuid", nil)
		req.Header.Set("Authorization", "Bearer "+playerPair.AccessToken)
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, req)

		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected status %d (reached handler UUID validation), got %d", http.StatusBadRequest, rec.Code)
		}
	})

	// Verify author and admin pass the role middleware (handler returns 400 on empty/invalid body without hitting DB).
	allowedRoles := []struct {
		role  string
		token string
	}{
		{"author", authorPair.AccessToken},
		{"admin", adminPair.AccessToken},
	}

	for _, ar := range allowedRoles {
		t.Run(ar.role+" passes role middleware on POST /api/challenges", func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/api/challenges", strings.NewReader("{}"))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Authorization", "Bearer "+ar.token)
			rec := httptest.NewRecorder()
			e.ServeHTTP(rec, req)

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("expected status %d (passed role middleware), got %d (body=%s)", http.StatusBadRequest, rec.Code, rec.Body.String())
			}
		})

		t.Run(ar.role+" passes role middleware on PATCH /api/challenges/:id", func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPatch, "/api/challenges/"+sampleID, strings.NewReader("{invalid-json"))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Authorization", "Bearer "+ar.token)
			rec := httptest.NewRecorder()
			e.ServeHTTP(rec, req)

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("expected status %d (passed role middleware), got %d (body=%s)", http.StatusBadRequest, rec.Code, rec.Body.String())
			}
		})

		t.Run(ar.role+" passes role middleware on POST /api/challenges/:id/artifact", func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/api/challenges/"+sampleID+"/artifact", strings.NewReader(""))
			req.Header.Set("Authorization", "Bearer "+ar.token)
			rec := httptest.NewRecorder()
			e.ServeHTTP(rec, req)

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("expected status %d (passed role middleware), got %d (body=%s)", http.StatusBadRequest, rec.Code, rec.Body.String())
			}
		})
	}
}

func TestRegisterDisabledReturnsForbidden(t *testing.T) {
	t.Run("AllowSelfRegister=false returns 403", func(t *testing.T) {
		cfg := testConfig()
		cfg.AllowSelfRegister = false
		e, _ := New(cfg, nil)

		req := httptest.NewRequest(http.MethodPost, "/api/auth/register", strings.NewReader(`{"username":"alice","password":"password123"}`))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, req)

		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected status %d, got %d (body=%s)", http.StatusForbidden, rec.Code, rec.Body.String())
		}
	})

	t.Run("AllowSelfRegister=true reaches handler validation", func(t *testing.T) {
		cfg := testConfig()
		cfg.AllowSelfRegister = true
		e, _ := New(cfg, nil)

		req := httptest.NewRequest(http.MethodPost, "/api/auth/register", strings.NewReader(`{}`))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, req)

		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected status %d, got %d (body=%s)", http.StatusBadRequest, rec.Code, rec.Body.String())
		}
	})
}

func TestInternalInstanceCredentialsAuth(t *testing.T) {
	const (
		masterSecret = "super-secret-master-internal-token"
		instanceA    = "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa"
		instanceB    = "bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb"
	)

	cfg := testConfig()
	cfg.InternalAPIToken = masterSecret
	e, _ := New(cfg, nil)

	tokenA := auth.DeriveInstanceToken(masterSecret, instanceA)
	tokenB := auth.DeriveInstanceToken(masterSecret, instanceB)
	targetPath := "/internal/instances/" + instanceB + "/credentials"

	tests := []struct {
		name       string
		headerVal  string
		wantStatus int
	}{
		{
			name:       "missing token rejected with 401",
			headerVal:  "",
			wantStatus: http.StatusUnauthorized,
		},
		{
			name:       "HMAC token derived for instanceA rejected on instanceB with 401",
			headerVal:  tokenA,
			wantStatus: http.StatusUnauthorized,
		},
		{
			name:       "raw master secret rejected with 401",
			headerVal:  masterSecret,
			wantStatus: http.StatusUnauthorized,
		},
		{
			name:       "valid HMAC token derived for instanceB passes middleware and hits 400 missing password",
			headerVal:  tokenB,
			wantStatus: http.StatusBadRequest,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, targetPath, strings.NewReader(`{"username":"ctf"}`))
			req.Header.Set("Content-Type", "application/json")
			if tc.headerVal != "" {
				req.Header.Set("X-Internal-Token", tc.headerVal)
			}
			rec := httptest.NewRecorder()
			e.ServeHTTP(rec, req)

			if rec.Code != tc.wantStatus {
				t.Fatalf("expected status %d, got %d (body=%s)", tc.wantStatus, rec.Code, rec.Body.String())
			}
		})
	}
}

func TestJWTTokenTypeEnforcement(t *testing.T) {
	e, _ := New(testConfig(), nil)

	pair, err := auth.IssueTokenPair("00000000-0000-0000-0000-000000000001", "player", "test-secret", 60)
	if err != nil {
		t.Fatalf("issue token pair: %v", err)
	}

	t.Run("refresh token rejected on GET /api/challenges with 401", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/challenges", nil)
		req.Header.Set("Authorization", "Bearer "+pair.RefreshToken)
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, req)

		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("expected status %d, got %d (body=%s)", http.StatusUnauthorized, rec.Code, rec.Body.String())
		}
	})

	t.Run("access token rejected on POST /api/auth/refresh with 401", func(t *testing.T) {
		body := `{"refresh_token":"` + pair.AccessToken + `"}`
		req := httptest.NewRequest(http.MethodPost, "/api/auth/refresh", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, req)

		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("expected status %d, got %d (body=%s)", http.StatusUnauthorized, rec.Code, rec.Body.String())
		}
	})
}

func TestAdminDeleteInstanceRBAC(t *testing.T) {
	e, _ := New(testConfig(), nil)

	playerPair, err := auth.IssueTokenPair("00000000-0000-0000-0000-000000000001", "player", "test-secret", 60)
	if err != nil {
		t.Fatalf("issue player token: %v", err)
	}
	authorPair, err := auth.IssueTokenPair("00000000-0000-0000-0000-000000000002", "author", "test-secret", 60)
	if err != nil {
		t.Fatalf("issue author token: %v", err)
	}
	adminPair, err := auth.IssueTokenPair("00000000-0000-0000-0000-000000000003", "admin", "test-secret", 60)
	if err != nil {
		t.Fatalf("issue admin token: %v", err)
	}

	t.Run("player is forbidden", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodDelete, "/api/admin/instances/11111111-1111-1111-1111-111111111111", nil)
		req.Header.Set("Authorization", "Bearer "+playerPair.AccessToken)
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403, got %d", rec.Code)
		}
	})

	t.Run("author is forbidden", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodDelete, "/api/admin/instances/11111111-1111-1111-1111-111111111111", nil)
		req.Header.Set("Authorization", "Bearer "+authorPair.AccessToken)
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403, got %d", rec.Code)
		}
	})

	t.Run("admin passes role middleware and reaches handler UUID validation", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodDelete, "/api/admin/instances/not-a-uuid", nil)
		req.Header.Set("Authorization", "Bearer "+adminPair.AccessToken)
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 (reached handler), got %d (body=%s)", rec.Code, rec.Body.String())
		}
	})
}

func TestAuthConfigAndLogoutRoutes(t *testing.T) {
	t.Run("GET /api/auth/config returns allow_self_register without auth", func(t *testing.T) {
		for _, allow := range []bool{true, false} {
			cfg := testConfig()
			cfg.AllowSelfRegister = allow
			e, _ := New(cfg, nil)

			req := httptest.NewRequest(http.MethodGet, "/api/auth/config", nil)
			rec := httptest.NewRecorder()
			e.ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("allow=%v: expected 200, got %d", allow, rec.Code)
			}
			var resp map[string]bool
			if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if resp["allow_self_register"] != allow {
				t.Fatalf("allow_self_register = %v, want %v", resp["allow_self_register"], allow)
			}
		}
	})

	t.Run("POST /api/auth/logout clears refresh cookie with 204", func(t *testing.T) {
		cfg := testConfig()
		cfg.CookieSecure = true
		e, _ := New(cfg, nil)

		req := httptest.NewRequest(http.MethodPost, "/api/auth/logout", nil)
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, req)

		if rec.Code != http.StatusNoContent {
			t.Fatalf("expected 204, got %d", rec.Code)
		}
		var found *http.Cookie
		for _, c := range rec.Result().Cookies() {
			if c.Name == handler.RefreshTokenCookieName {
				found = c
				break
			}
		}
		if found == nil {
			t.Fatalf("expected Set-Cookie for %q", handler.RefreshTokenCookieName)
		}
		if found.MaxAge != -1 || !found.HttpOnly || !found.Secure || found.Path != "/api/auth" || found.SameSite != http.SameSiteLaxMode {
			t.Fatalf("unexpected cleared cookie attributes: %+v", found)
		}
	})
}

func TestSSOCTFdRouteFailClosedWithoutRedis(t *testing.T) {
	const (
		ssoSecret = "router-test-sso-secret"
		nonce     = "abcdef0123456789abcdef0123456789"
	)
	cfg := testConfig()
	cfg.CTFdSSOSecret = ssoSecret
	cfg.CTFdSSOMaxSkewSeconds = 120
	cfg.RedisURL = ""
	e, _ := New(cfg, nil)

	ts := time.Now().Unix()
	mac := hmac.New(sha256.New, []byte(ssoSecret))
	mac.Write([]byte(fmt.Sprintf("%d:%s:%d:%s", 7, "alice", ts, nonce)))
	sig := hex.EncodeToString(mac.Sum(nil))
	body := fmt.Sprintf(`{"ctfd_user_id":7,"username":"alice","timestamp":%d,"nonce":%q,"signature":%q}`, ts, nonce, sig)

	req := httptest.NewRequest(http.MethodPost, "/api/auth/sso/ctfd", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 ServiceUnavailable when RedisURL is empty, got %d (body=%s)", rec.Code, rec.Body.String())
	}
}

func TestCORSPreflightExplicitHeadersWithCredentials(t *testing.T) {
	cfg := testConfig()
	cfg.AllowedOrigins = []string{"http://localhost:3000"}
	e, _ := New(cfg, nil)

	req := httptest.NewRequest(http.MethodOptions, "/api/auth/login", nil)
	req.Header.Set("Origin", "http://localhost:3000")
	req.Header.Set("Access-Control-Request-Method", http.MethodPost)
	req.Header.Set("Access-Control-Request-Headers", "authorization, content-type")
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("expected 204 No Content for CORS preflight, got %d", rec.Code)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "http://localhost:3000" {
		t.Fatalf("Access-Control-Allow-Origin = %q, want %q", got, "http://localhost:3000")
	}
	if got := rec.Header().Get("Access-Control-Allow-Credentials"); got != "true" {
		t.Fatalf("Access-Control-Allow-Credentials = %q, want %q", got, "true")
	}

	allowHeaders := rec.Header().Get("Access-Control-Allow-Headers")
	if strings.Contains(allowHeaders, "*") {
		t.Fatalf("Access-Control-Allow-Headers must not contain wildcard '*' when AllowCredentials=true, got %q", allowHeaders)
	}
	for _, want := range []string{"Origin", "Content-Type", "Accept", "Authorization", "X-Requested-With"} {
		if !strings.Contains(allowHeaders, want) {
			t.Fatalf("Access-Control-Allow-Headers = %q, missing %q", allowHeaders, want)
		}
	}
}
