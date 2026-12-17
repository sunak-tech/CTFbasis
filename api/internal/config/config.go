package config

import (
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"

	"github.com/joho/godotenv"
)

type Config struct {
	Debug bool

	BaseDomain  string
	ConnectHost string

	IngressEntryPoint             string
	IngressTLSEnabled             bool
	IngressURLScheme              string
	IngressPublicPort             int
	NodePortExternalTrafficPolicy string

	PostgresHost     string
	PostgresPort     int
	PostgresDB       string
	PostgresUser     string
	PostgresPassword string
	PostgresSSLMode  string
	AutoMigrate      bool

	RedisURL      string
	RedisPassword string

	JWTSecret        string
	JWTAlgorithm     string
	JWTExpireMinutes int

	RegistryURL          string
	RegistryCACertFile   string
	RegistryPushUsername string
	RegistryPushPassword string
	RegistryInsecure     bool

	Kubeconfig          string
	InCluster           bool
	DefaultRuntimeClass string
	ChallengeNodePool   string
	WebRequireNonRoot   bool

	AllowSelfRegister bool
	CookieSecure      bool
	MaxArtifactMB     int

	DefaultTTLSeconds      int
	MaxInstancesPerUser    int
	MaxTotalInstances      int
	RateLimitAuthPerMin    int
	RateLimitSpawnPerMin   int
	TCPPortRangeStart      int
	TCPPortRangeEnd        int
	SSHPortRangeStart      int
	SSHPortRangeEnd        int
	CleanupIntervalSeconds int

	InternalAPIToken   string
	InternalAPIBaseURL string
	AllowedOrigins     []string

	CTFdSSOSecret         string
	CTFdSSOMaxSkewSeconds int

	AdminHost              string
	BootstrapAdminUsername string
	BootstrapAdminPassword string

	Port string
}

func Load() (*Config, error) {
	_ = godotenv.Load()

	debug := getEnvBool("DEBUG", false)

	cfg := &Config{
		Debug: debug,

		BaseDomain:  getEnv("BASE_DOMAIN", "challs.example.com"),
		ConnectHost: getEnv("CONNECT_HOST", ""),

		IngressEntryPoint:             getEnv("INGRESS_ENTRYPOINT", "web"),
		IngressTLSEnabled:             getEnvBool("INGRESS_TLS_ENABLED", false),
		IngressURLScheme:              strings.ToLower(getEnv("INGRESS_URL_SCHEME", "https")),
		IngressPublicPort:             getEnvInt("INGRESS_PUBLIC_PORT", 0),
		NodePortExternalTrafficPolicy: getEnv("NODEPORT_EXTERNAL_TRAFFIC_POLICY", "Local"),

		PostgresHost:     getEnv("POSTGRES_HOST", "localhost"),
		PostgresPort:     getEnvInt("POSTGRES_PORT", 5432),
		PostgresDB:       getEnv("POSTGRES_DB", "ctfbasis"),
		PostgresUser:     getEnv("POSTGRES_USER", "ctfbasis"),
		PostgresPassword: getEnv("POSTGRES_PASSWORD", "ctfbasis"),
		PostgresSSLMode:  getEnv("POSTGRES_SSLMODE", "disable"),
		AutoMigrate:      getEnvBool("AUTO_MIGRATE", true),

		RedisURL:      getEnv("REDIS_URL", "redis://localhost:6379"),
		RedisPassword: getEnv("REDIS_PASSWORD", ""),

		JWTSecret:        getEnv("JWT_SECRET", "changeme"),
		JWTAlgorithm:     getEnv("JWT_ALGORITHM", "HS256"),
		JWTExpireMinutes: getEnvInt("JWT_EXPIRE_MINUTES", 1440),

		RegistryURL:          getEnv("REGISTRY_URL", "zot.ctf-system.svc.cluster.local:5000"),
		RegistryCACertFile:   getEnv("REGISTRY_CA_CERT_FILE", ""),
		RegistryPushUsername: getEnv("REGISTRY_PUSH_USERNAME", ""),
		RegistryPushPassword: getEnv("REGISTRY_PUSH_PASSWORD", ""),
		RegistryInsecure:     getEnvBool("REGISTRY_INSECURE", false),

		Kubeconfig:          getEnv("KUBECONFIG", "/etc/rancher/k3s/k3s.yaml"),
		InCluster:           getEnvBool("IN_CLUSTER", false),
		DefaultRuntimeClass: getEnv("DEFAULT_RUNTIME_CLASS", "gvisor"),
		ChallengeNodePool:   getEnv("CHALLENGE_NODE_POOL", ""),
		WebRequireNonRoot:   getEnvBool("WEB_REQUIRE_NON_ROOT", false),

		AllowSelfRegister: getEnvBool("ALLOW_SELF_REGISTER", true),
		CookieSecure:      getEnvBool("COOKIE_SECURE", !debug),
		MaxArtifactMB:     getEnvInt("MAX_ARTIFACT_MB", 512),

		DefaultTTLSeconds:      getEnvInt("DEFAULT_TTL_SECONDS", 1800),
		MaxInstancesPerUser:    getEnvInt("MAX_INSTANCES_PER_USER", 3),
		MaxTotalInstances:      getEnvInt("MAX_TOTAL_INSTANCES", 100),
		RateLimitAuthPerMin:    getEnvInt("RATE_LIMIT_AUTH_PER_MIN", 20),
		RateLimitSpawnPerMin:   getEnvInt("RATE_LIMIT_SPAWN_PER_MIN", 10),
		TCPPortRangeStart:      getEnvInt("TCP_PORT_RANGE_START", 30000),
		TCPPortRangeEnd:        getEnvInt("TCP_PORT_RANGE_END", 31000),
		SSHPortRangeStart:      getEnvInt("SSH_PORT_RANGE_START", 32000),
		SSHPortRangeEnd:        getEnvInt("SSH_PORT_RANGE_END", 32767),
		CleanupIntervalSeconds: getEnvInt("CLEANUP_INTERVAL_SECONDS", 60),

		InternalAPIToken:   getEnv("INTERNAL_API_TOKEN", "changeme"),
		InternalAPIBaseURL: getEnv("INTERNAL_API_BASE_URL", "http://challenge-api.ctf-system.svc.cluster.local:8080"),
		AllowedOrigins:     getEnvSlice("ALLOWED_ORIGINS", []string{"http://localhost:5173"}),

		CTFdSSOSecret:         getEnv("CTFD_SSO_SECRET", ""),
		CTFdSSOMaxSkewSeconds: getEnvInt("CTFD_SSO_MAX_SKEW_SECONDS", 120),

		AdminHost:              normalizeHost(getEnv("ADMIN_HOST", "")),
		BootstrapAdminUsername: getEnv("BOOTSTRAP_ADMIN_USERNAME", ""),
		BootstrapAdminPassword: getEnv("BOOTSTRAP_ADMIN_PASSWORD", ""),

		Port: getEnv("PORT", "8080"),
	}

	// pwn/ssh の接続先ホストは未設定なら BASE_DOMAIN にフォールバックする
	// (web_shared のサブドメインルーティングとは別役割のため CONNECT_HOST を分離した)
	if cfg.ConnectHost == "" {
		cfg.ConnectHost = cfg.BaseDomain
	}

	switch {
	case strings.EqualFold(cfg.NodePortExternalTrafficPolicy, "Local"):
		cfg.NodePortExternalTrafficPolicy = "Local"
	case strings.EqualFold(cfg.NodePortExternalTrafficPolicy, "Cluster"):
		cfg.NodePortExternalTrafficPolicy = "Cluster"
	default:
		return nil, fmt.Errorf("NODEPORT_EXTERNAL_TRAFFIC_POLICY must be Local or Cluster, got %q", cfg.NodePortExternalTrafficPolicy)
	}

	if cfg.CleanupIntervalSeconds <= 0 {
		return nil, fmt.Errorf("CLEANUP_INTERVAL_SECONDS must be positive, got %d", cfg.CleanupIntervalSeconds)
	}

	if !cfg.Debug {
		if err := validateProductionSecret("JWT_SECRET", cfg.JWTSecret); err != nil {
			return nil, err
		}
		if err := validateProductionSecret("INTERNAL_API_TOKEN", cfg.InternalAPIToken); err != nil {
			return nil, err
		}
	}

	if (cfg.BootstrapAdminUsername == "") != (cfg.BootstrapAdminPassword == "") {
		return nil, fmt.Errorf("BOOTSTRAP_ADMIN_USERNAME and BOOTSTRAP_ADMIN_PASSWORD must both be set or both be empty")
	}
	if cfg.BootstrapAdminPassword != "" {
		minLen := 12
		if cfg.Debug {
			minLen = 8
		}
		if len(cfg.BootstrapAdminPassword) < minLen {
			return nil, fmt.Errorf("BOOTSTRAP_ADMIN_PASSWORD must be at least %d characters (got %d)", minLen, len(cfg.BootstrapAdminPassword))
		}
	}

	return cfg, nil
}

func isDigitsOnly(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func normalizeHost(raw string) string {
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

func validateProductionSecret(name, value string) error {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return fmt.Errorf("%s must not be empty in production (set DEBUG=true to bypass)", name)
	}
	if strings.HasPrefix(strings.ToLower(trimmed), "changeme") {
		return fmt.Errorf("%s must not use a placeholder value in production (set DEBUG=true to bypass)", name)
	}
	if len(trimmed) < 32 {
		return fmt.Errorf("%s must be at least 32 bytes in production (got %d; set DEBUG=true to bypass)", name, len(trimmed))
	}
	return nil
}

func getEnv(key, defaultValue string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return defaultValue
}

func getEnvInt(key string, defaultValue int) int {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return defaultValue
	}

	parsed, err := strconv.Atoi(value)
	if err != nil {
		return defaultValue
	}

	return parsed
}

func getEnvBool(key string, defaultValue bool) bool {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return defaultValue
	}

	parsed, err := strconv.ParseBool(value)
	if err != nil {
		return defaultValue
	}

	return parsed
}

func getEnvSlice(key string, defaultValue []string) []string {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return defaultValue
	}

	parts := strings.Split(value, ",")
	result := make([]string, 0, len(parts))
	for _, part := range parts {
		trimmed := strings.TrimSpace(part)
		if trimmed != "" {
			result = append(result, trimmed)
		}
	}

	if len(result) == 0 {
		return defaultValue
	}

	return result
}
