package router

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sunak-tech/CTFbasis/api/internal/auth"
	"github.com/sunak-tech/CTFbasis/api/internal/config"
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
