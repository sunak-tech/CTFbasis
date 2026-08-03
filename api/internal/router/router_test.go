package router

import (
	"net/http"
	"net/http/httptest"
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
