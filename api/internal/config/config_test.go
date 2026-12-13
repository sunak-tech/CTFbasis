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
