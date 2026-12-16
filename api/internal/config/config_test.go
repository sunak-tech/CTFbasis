package config

import "testing"

func clearTestEnv(t *testing.T) {
	t.Helper()
	keys := []string{
		"DEBUG",
		"JWT_SECRET",
		"INTERNAL_API_TOKEN",
		"INGRESS_ENTRYPOINT",
		"INGRESS_TLS_ENABLED",
		"INGRESS_URL_SCHEME",
		"INGRESS_PUBLIC_PORT",
		"NODEPORT_EXTERNAL_TRAFFIC_POLICY",
		"COOKIE_SECURE",
		"ADMIN_HOST",
		"BOOTSTRAP_ADMIN_USERNAME",
		"BOOTSTRAP_ADMIN_PASSWORD",
		"AUTO_MIGRATE",
	}
	for _, k := range keys {
		t.Setenv(k, "")
	}
}

func TestLoad_ProductionSecretValidation(t *testing.T) {
	const (
		validJWTSecret = "0123456789abcdef0123456789abcdef" // 32 bytes
		validInternal  = "fedcba9876543210fedcba9876543210" // 32 bytes
		shortSecret    = "0123456789abcdef0123456789abcde"  // 31 bytes
	)

	tests := []struct {
		name          string
		jwtSecret     string
		internalToken string
		wantErr       bool
	}{
		{
			name:          "default changeme rejected",
			jwtSecret:     "",
			internalToken: "",
			wantErr:       true,
		},
		{
			name:          "jwt literal changeme rejected",
			jwtSecret:     "changeme",
			internalToken: validInternal,
			wantErr:       true,
		},
		{
			name:          "jwt changeme_jwt_secret rejected",
			jwtSecret:     "changeme_jwt_secret",
			internalToken: validInternal,
			wantErr:       true,
		},
		{
			name:          "jwt changeme prefix 32+ bytes rejected",
			jwtSecret:     "changeme_0123456789abcdef0123456789abcdef",
			internalToken: validInternal,
			wantErr:       true,
		},
		{
			name:          "jwt CHANGEME uppercase prefix rejected",
			jwtSecret:     "CHANGEME_0123456789abcdef0123456789abcdef",
			internalToken: validInternal,
			wantErr:       true,
		},
		{
			name:          "jwt shorter than 32 bytes rejected",
			jwtSecret:     shortSecret,
			internalToken: validInternal,
			wantErr:       true,
		},
		{
			name:          "internal literal changeme rejected",
			jwtSecret:     validJWTSecret,
			internalToken: "changeme",
			wantErr:       true,
		},
		{
			name:          "internal changeme_internal_api_token rejected",
			jwtSecret:     validJWTSecret,
			internalToken: "changeme_internal_api_token",
			wantErr:       true,
		},
		{
			name:          "internal changeme prefix 32+ bytes rejected",
			jwtSecret:     validJWTSecret,
			internalToken: "changeme_fedcba9876543210fedcba9876543210",
			wantErr:       true,
		},
		{
			name:          "internal shorter than 32 bytes rejected",
			jwtSecret:     validJWTSecret,
			internalToken: shortSecret,
			wantErr:       true,
		},
		{
			name:          "valid 32+ byte non-changeme secrets accepted",
			jwtSecret:     validJWTSecret,
			internalToken: validInternal,
			wantErr:       false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			clearTestEnv(t)
			t.Setenv("DEBUG", "false")
			if tc.jwtSecret != "" {
				t.Setenv("JWT_SECRET", tc.jwtSecret)
			}
			if tc.internalToken != "" {
				t.Setenv("INTERNAL_API_TOKEN", tc.internalToken)
			}

			cfg, err := Load()
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error from Load(), got nil (cfg=%+v)", cfg)
				}
				return
			}
			if err != nil {
				t.Fatalf("expected Load() to succeed, got error: %v", err)
			}
			if cfg.JWTSecret != tc.jwtSecret {
				t.Fatalf("JWTSecret = %q, want %q", cfg.JWTSecret, tc.jwtSecret)
			}
			if cfg.InternalAPIToken != tc.internalToken {
				t.Fatalf("InternalAPIToken = %q, want %q", cfg.InternalAPIToken, tc.internalToken)
			}
		})
	}
}

func TestLoad_DebugAllowsDefaultsAndChecksIngressNodePortDefaults(t *testing.T) {
	clearTestEnv(t)
	t.Setenv("DEBUG", "true")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() with DEBUG=true failed: %v", err)
	}

	if !cfg.Debug {
		t.Fatal("expected Debug=true")
	}
	if cfg.IngressEntryPoint != "web" {
		t.Fatalf("IngressEntryPoint = %q, want %q", cfg.IngressEntryPoint, "web")
	}
	if cfg.IngressTLSEnabled {
		t.Fatalf("IngressTLSEnabled = %v, want false", cfg.IngressTLSEnabled)
	}
	if cfg.IngressURLScheme != "https" {
		t.Fatalf("IngressURLScheme = %q, want %q", cfg.IngressURLScheme, "https")
	}
	if cfg.IngressPublicPort != 0 {
		t.Fatalf("IngressPublicPort = %d, want 0", cfg.IngressPublicPort)
	}
	if cfg.NodePortExternalTrafficPolicy != "Local" {
		t.Fatalf("NodePortExternalTrafficPolicy = %q, want %q", cfg.NodePortExternalTrafficPolicy, "Local")
	}
}

func TestLoad_CookieSecureDefaultsAndOverrides(t *testing.T) {
	const (
		validJWTSecret = "0123456789abcdef0123456789abcdef"
		validInternal  = "fedcba9876543210fedcba9876543210"
	)

	tests := []struct {
		name         string
		debug        string
		cookieSecure string
		want         bool
	}{
		{
			name:         "unset defaults to true when DEBUG=false",
			debug:        "false",
			cookieSecure: "",
			want:         true,
		},
		{
			name:         "unset defaults to false when DEBUG=true",
			debug:        "true",
			cookieSecure: "",
			want:         false,
		},
		{
			name:         "explicit false overrides DEBUG=false",
			debug:        "false",
			cookieSecure: "false",
			want:         false,
		},
		{
			name:         "explicit true overrides DEBUG=true",
			debug:        "true",
			cookieSecure: "true",
			want:         true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			clearTestEnv(t)
			t.Setenv("DEBUG", tc.debug)
			t.Setenv("JWT_SECRET", validJWTSecret)
			t.Setenv("INTERNAL_API_TOKEN", validInternal)
			if tc.cookieSecure != "" {
				t.Setenv("COOKIE_SECURE", tc.cookieSecure)
			}

			cfg, err := Load()
			if err != nil {
				t.Fatalf("Load() unexpected error: %v", err)
			}
			if cfg.CookieSecure != tc.want {
				t.Fatalf("CookieSecure = %v, want %v", cfg.CookieSecure, tc.want)
			}
		})
	}
}

func TestLoad_AdminHostNormalization(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{name: "default empty", raw: "", want: ""},
		{name: "lowercase host", raw: "admin.example.org", want: "admin.example.org"},
		{name: "mixed case with whitespace and port", raw: "  Admin.Example.Org:8443  ", want: "admin.example.org"},
		{name: "trailing dot with port", raw: "ADMIN.EXAMPLE.ORG.:443", want: "admin.example.org"},
		{name: "ipv6 with port", raw: "[::1]:8080", want: "::1"},
		{name: "ipv6 without port", raw: "[2001:DB8::1]", want: "2001:db8::1"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			clearTestEnv(t)
			t.Setenv("DEBUG", "true")
			if tc.raw != "" {
				t.Setenv("ADMIN_HOST", tc.raw)
			}

			cfg, err := Load()
			if err != nil {
				t.Fatalf("Load() unexpected error: %v", err)
			}
			if cfg.AdminHost != tc.want {
				t.Fatalf("AdminHost = %q, want %q", cfg.AdminHost, tc.want)
			}
		})
	}
}

func TestLoad_BootstrapAdminValidation(t *testing.T) {
	const (
		validJWTSecret = "0123456789abcdef0123456789abcdef"
		validInternal  = "fedcba9876543210fedcba9876543210"
	)

	tests := []struct {
		name     string
		debug    string
		username string
		password string
		wantErr  bool
	}{
		{
			name:    "both unset is valid",
			debug:   "false",
			wantErr: false,
		},
		{
			name:     "only username set is rejected",
			debug:    "true",
			username: "rootadmin",
			wantErr:  true,
		},
		{
			name:     "only password set is rejected",
			debug:    "true",
			password: "strongpassword123",
			wantErr:  true,
		},
		{
			name:     "prod rejects 11-char password",
			debug:    "false",
			username: "rootadmin",
			password: "12345678901",
			wantErr:  true,
		},
		{
			name:     "prod accepts 12-char password",
			debug:    "false",
			username: "rootadmin",
			password: "123456789012",
			wantErr:  false,
		},
		{
			name:     "debug rejects 7-char password",
			debug:    "true",
			username: "rootadmin",
			password: "1234567",
			wantErr:  true,
		},
		{
			name:     "debug accepts 8-char password",
			debug:    "true",
			username: "rootadmin",
			password: "12345678",
			wantErr:  false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			clearTestEnv(t)
			t.Setenv("DEBUG", tc.debug)
			t.Setenv("JWT_SECRET", validJWTSecret)
			t.Setenv("INTERNAL_API_TOKEN", validInternal)
			if tc.username != "" {
				t.Setenv("BOOTSTRAP_ADMIN_USERNAME", tc.username)
			}
			if tc.password != "" {
				t.Setenv("BOOTSTRAP_ADMIN_PASSWORD", tc.password)
			}

			cfg, err := Load()
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error from Load(), got nil (cfg=%+v)", cfg)
				}
				return
			}
			if err != nil {
				t.Fatalf("Load() unexpected error: %v", err)
			}
			if cfg.BootstrapAdminUsername != tc.username {
				t.Fatalf("BootstrapAdminUsername = %q, want %q", cfg.BootstrapAdminUsername, tc.username)
			}
			if cfg.BootstrapAdminPassword != tc.password {
				t.Fatalf("BootstrapAdminPassword mismatch")
			}
		})
	}
}

func TestLoad_AutoMigrateDefaultAndOverride(t *testing.T) {
	const (
		validJWTSecret = "0123456789abcdef0123456789abcdef"
		validInternal  = "fedcba9876543210fedcba9876543210"
	)

	tests := []struct {
		name        string
		debug       string
		autoMigrate string
		want        bool
	}{
		{
			name:        "unset defaults to true in production",
			debug:       "false",
			autoMigrate: "",
			want:        true,
		},
		{
			name:        "unset defaults to true in debug",
			debug:       "true",
			autoMigrate: "",
			want:        true,
		},
		{
			name:        "explicit false disables auto migrate",
			debug:       "false",
			autoMigrate: "false",
			want:        false,
		},
		{
			name:        "explicit 0 disables auto migrate",
			debug:       "true",
			autoMigrate: "0",
			want:        false,
		},
		{
			name:        "explicit true enables auto migrate",
			debug:       "false",
			autoMigrate: "true",
			want:        true,
		},
		{
			name:        "invalid value falls back to default true",
			debug:       "true",
			autoMigrate: "not-a-bool",
			want:        true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			clearTestEnv(t)
			t.Setenv("DEBUG", tc.debug)
			t.Setenv("JWT_SECRET", validJWTSecret)
			t.Setenv("INTERNAL_API_TOKEN", validInternal)
			if tc.autoMigrate != "" {
				t.Setenv("AUTO_MIGRATE", tc.autoMigrate)
			}

			cfg, err := Load()
			if err != nil {
				t.Fatalf("Load() unexpected error: %v", err)
			}
			if cfg.AutoMigrate != tc.want {
				t.Fatalf("AutoMigrate = %v, want %v", cfg.AutoMigrate, tc.want)
			}
		})
	}
}
