package router

import (
	"net/http"
	"net/http/httptest"
	"testing"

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
