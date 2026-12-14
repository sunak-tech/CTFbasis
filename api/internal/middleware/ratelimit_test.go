package middleware

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/labstack/echo/v4"
)

type stubRateLimitStore struct {
	counts map[string]int
	err    error
}

func (s *stubRateLimitStore) Allow(_ context.Context, key string, limit int, window time.Duration) (bool, time.Duration, error) {
	if s.err != nil {
		return false, 0, s.err
	}
	if s.counts == nil {
		s.counts = make(map[string]int)
	}
	s.counts[key]++
	if s.counts[key] > limit {
		return false, window, nil
	}
	return true, 0, nil
}

func TestRateLimit_EnforcesLimitAndSetsRetryAfter(t *testing.T) {
	store := &stubRateLimitStore{}
	e := echo.New()
	e.POST("/login", func(c echo.Context) error {
		return c.NoContent(http.StatusOK)
	}, RateLimit(store, "auth", 2, time.Minute, KeyByClientIP))

	for i := 1; i <= 3; i++ {
		req := httptest.NewRequest(http.MethodPost, "/login", nil)
		req.RemoteAddr = "203.0.113.10:12345"
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, req)

		if i <= 2 && rec.Code != http.StatusOK {
			t.Fatalf("attempt %d: expected 200, got %d", i, rec.Code)
		}
		if i == 3 {
			if rec.Code != http.StatusTooManyRequests {
				t.Fatalf("attempt 3: expected 429, got %d", rec.Code)
			}
			if rec.Header().Get("Retry-After") == "" {
				t.Fatal("expected Retry-After header on 429 response")
			}
		}
	}
}

func TestRateLimit_FailOpenOnStoreError(t *testing.T) {
	store := &stubRateLimitStore{err: errors.New("redis down")}
	e := echo.New()
	e.POST("/spawn", func(c echo.Context) error {
		return c.NoContent(http.StatusOK)
	}, RateLimit(store, "spawn", 1, time.Minute, KeyByUserIDOrIP))

	req := httptest.NewRequest(http.MethodPost, "/spawn", nil)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected fail-open 200 on backend error, got %d", rec.Code)
	}
}
