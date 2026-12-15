package middleware

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/labstack/echo/v4"
)

func TestNormalizeHost(t *testing.T) {
	tests := []struct {
		raw  string
		want string
	}{
		{"", ""},
		{"   ", ""},
		{"admin.example.org", "admin.example.org"},
		{"Admin.Example.Org", "admin.example.org"},
		{"  ADMIN.EXAMPLE.ORG:443  ", "admin.example.org"},
		{"admin.example.org.", "admin.example.org"},
		{"ADMIN.EXAMPLE.ORG.:8443", "admin.example.org"},
		{"admin.example.org:", "admin.example.org"},
		{"127.0.0.1:8080", "127.0.0.1"},
		{"[::1]:8080", "::1"},
		{"[::1]", "::1"},
		{"[2001:DB8::1]:443", "2001:db8::1"},
		{"admin.example.org:443@evil.com", "admin.example.org:443@evil.com"},
		{"[::1]:8080@evil.com", "[::1]:8080@evil.com"},
		{"admin.example.org:https", "admin.example.org:https"},
	}

	for _, tc := range tests {
		if got := NormalizeHost(tc.raw); got != tc.want {
			t.Errorf("NormalizeHost(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}
}

func TestIsAdminHostRequest(t *testing.T) {
	e := echo.New()

	tests := []struct {
		name           string
		adminHost      string
		reqHost        string
		xForwardedHost string
		want           bool
	}{
		{
			name:      "empty adminHost allows all hosts (local dev mode)",
			adminHost: "",
			reqHost:   "localhost:8080",
			want:      true,
		},
		{
			name:      "exact match",
			adminHost: "admin.example.org",
			reqHost:   "admin.example.org",
			want:      true,
		},
		{
			name:      "mixed case and port on request host",
			adminHost: "admin.example.org",
			reqHost:   "ADMIN.Example.ORG:443",
			want:      true,
		},
		{
			name:      "trailing dot on request host",
			adminHost: "admin.example.org",
			reqHost:   "admin.example.org.:8443",
			want:      true,
		},
		{
			name:      "ipv6 with port matches configured ipv6",
			adminHost: "[::1]:8080",
			reqHost:   "[::1]:9090",
			want:      true,
		},
		{
			name:      "portal host rejected",
			adminHost: "admin.example.org",
			reqHost:   "portal.example.org",
			want:      false,
		},
		{
			name:           "spoofed X-Forwarded-Host is ignored",
			adminHost:      "admin.example.org",
			reqHost:        "portal.example.org",
			xForwardedHost: "admin.example.org",
			want:           false,
		},
		{
			name:           "X-Forwarded-Host portal does not override true admin Host",
			adminHost:      "admin.example.org",
			reqHost:        "admin.example.org:443",
			xForwardedHost: "portal.example.org",
			want:           true,
		},
		{
			name:      "malformed non-numeric port segment does not match adminHost",
			adminHost: "admin.example.org",
			reqHost:   "admin.example.org:443@evil.com",
			want:      false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/admin/users", nil)
			req.Host = tc.reqHost
			if tc.xForwardedHost != "" {
				req.Header.Set("X-Forwarded-Host", tc.xForwardedHost)
			}
			rec := httptest.NewRecorder()
			c := e.NewContext(req, rec)

			if got := IsAdminHostRequest(c, tc.adminHost); got != tc.want {
				t.Fatalf("IsAdminHostRequest(host=%q, xfh=%q, adminHost=%q) = %v, want %v",
					tc.reqHost, tc.xForwardedHost, tc.adminHost, got, tc.want)
			}
		})
	}
}

func TestRequireAdminHost(t *testing.T) {
	e := echo.New()

	t.Run("allows matching host and calls next", func(t *testing.T) {
		called := false
		mw := RequireAdminHost("admin.example.org")
		handler := mw(func(c echo.Context) error {
			called = true
			return c.NoContent(http.StatusOK)
		})

		req := httptest.NewRequest(http.MethodGet, "/api/admin/users", nil)
		req.Host = "ADMIN.EXAMPLE.ORG:443"
		rec := httptest.NewRecorder()

		if err := handler(e.NewContext(req, rec)); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !called || rec.Code != http.StatusOK {
			t.Fatalf("called=%v, status=%d; want called=true, status=200", called, rec.Code)
		}
	})

	t.Run("returns 404 on non-admin host even with spoofed X-Forwarded-Host", func(t *testing.T) {
		called := false
		mw := RequireAdminHost("admin.example.org")
		handler := mw(func(c echo.Context) error {
			called = true
			return c.NoContent(http.StatusOK)
		})

		req := httptest.NewRequest(http.MethodGet, "/api/admin/users", nil)
		req.Host = "portal.example.org"
		req.Header.Set("X-Forwarded-Host", "admin.example.org")
		rec := httptest.NewRecorder()

		err := handler(e.NewContext(req, rec))
		var httpErr *echo.HTTPError
		if !errors.As(err, &httpErr) || httpErr.Code != http.StatusNotFound {
			t.Fatalf("expected 404 NotFound, got %v", err)
		}
		if called {
			t.Fatal("next handler must not be called on non-admin host")
		}
	})

	t.Run("empty adminHost permits any host", func(t *testing.T) {
		called := false
		mw := RequireAdminHost("")
		handler := mw(func(c echo.Context) error {
			called = true
			return c.NoContent(http.StatusOK)
		})

		req := httptest.NewRequest(http.MethodGet, "/api/admin/users", nil)
		req.Host = "localhost:8080"
		rec := httptest.NewRecorder()

		if err := handler(e.NewContext(req, rec)); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !called {
			t.Fatal("expected next handler to be called when adminHost is empty")
		}
	})
}
