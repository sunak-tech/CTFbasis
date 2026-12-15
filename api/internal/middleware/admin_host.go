package middleware

import (
	"net"
	"strings"

	"github.com/labstack/echo/v4"
)

func isDigitsOnly(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// NormalizeHost normalizes a Host header value or configured hostname:
// trims whitespace, strips an optional numeric :port (handling IPv6 literals
// such as [::1]:8080 and empty ports like host:), removes a trailing FQDN dot,
// and lowercases the result. Non-numeric port segments (e.g. host:443@evil.com)
// are NOT stripped so malformed Host values never match a valid hostname.
func NormalizeHost(raw string) string {
	host := strings.TrimSpace(raw)
	if host == "" {
		return ""
	}
	if h, port, err := net.SplitHostPort(host); err == nil {
		if isDigitsOnly(port) {
			host = h
		}
	} else if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		host = host[1 : len(host)-1]
	}
	host = strings.TrimSuffix(host, ".")
	return strings.ToLower(host)
}

// IsAdminHostRequest reports whether the incoming request targets the configured
// admin host. When adminHost is empty (local single-host dev mode), it returns
// true for all requests.
//
// SECURITY: Always inspect c.Request().Host and NEVER trust X-Forwarded-Host,
// which can be spoofed by untrusted clients.
func IsAdminHostRequest(c echo.Context, adminHost string) bool {
	want := NormalizeHost(adminHost)
	if want == "" {
		return true
	}
	return NormalizeHost(c.Request().Host) == want
}

// RequireAdminHost restricts routes to requests arriving on adminHost.
// Non-admin-host requests receive 404 Not Found so administrative/author
// endpoints are not exposed on the player portal host.
//
// Future optional extension hook: when API-side defense-in-depth verification
// of Cloudflare Access JWTs (Cf-Access-Jwt-Assertion header) is enabled, it
// can be plugged into this single gate for all admin/author routes.
func RequireAdminHost(adminHost string) echo.MiddlewareFunc {
	normalizedAdminHost := NormalizeHost(adminHost)
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			if !IsAdminHostRequest(c, normalizedAdminHost) {
				return echo.ErrNotFound
			}
			// Future optional hook: verify Cf-Access-Jwt-Assertion header here.
			return next(c)
		}
	}
}
