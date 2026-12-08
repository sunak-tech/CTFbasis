package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/joho/godotenv"
)

type Config struct {
	Debug bool

	BaseDomain  string
	ConnectHost string

	PostgresHost     string
	PostgresPort     int
	PostgresDB       string
	PostgresUser     string
	PostgresPassword string

	RedisURL string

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

	AllowSelfRegister bool
	MaxArtifactMB     int

	DefaultTTLSeconds      int
	MaxInstancesPerUser    int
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

	Port string
}

func Load() (*Config, error) {
	_ = godotenv.Load()

	cfg := &Config{
		Debug: getEnvBool("DEBUG", false),

		BaseDomain:  getEnv("BASE_DOMAIN", "challs.example.com"),
		ConnectHost: getEnv("CONNECT_HOST", ""),

		PostgresHost:     getEnv("POSTGRES_HOST", "localhost"),
		PostgresPort:     getEnvInt("POSTGRES_PORT", 5432),
		PostgresDB:       getEnv("POSTGRES_DB", "ctfbasis"),
		PostgresUser:     getEnv("POSTGRES_USER", "ctfbasis"),
		PostgresPassword: getEnv("POSTGRES_PASSWORD", "ctfbasis"),

		RedisURL: getEnv("REDIS_URL", "redis://localhost:6379"),

		JWTSecret:        getEnv("JWT_SECRET", "changeme"),
		JWTAlgorithm:     getEnv("JWT_ALGORITHM", "HS256"),
		JWTExpireMinutes: getEnvInt("JWT_EXPIRE_MINUTES", 1440),

		RegistryURL:          getEnv("REGISTRY_URL", "registry.ctf-system.svc.cluster.local:5000"),
		RegistryCACertFile:   getEnv("REGISTRY_CA_CERT_FILE", ""),
		RegistryPushUsername: getEnv("REGISTRY_PUSH_USERNAME", ""),
		RegistryPushPassword: getEnv("REGISTRY_PUSH_PASSWORD", ""),
		RegistryInsecure:     getEnvBool("REGISTRY_INSECURE", false),

		Kubeconfig:          getEnv("KUBECONFIG", "/etc/rancher/k3s/k3s.yaml"),
		InCluster:           getEnvBool("IN_CLUSTER", false),
		DefaultRuntimeClass: getEnv("DEFAULT_RUNTIME_CLASS", "gvisor"),
		ChallengeNodePool:   getEnv("CHALLENGE_NODE_POOL", ""),

		AllowSelfRegister: getEnvBool("ALLOW_SELF_REGISTER", true),
		MaxArtifactMB:     getEnvInt("MAX_ARTIFACT_MB", 512),

		DefaultTTLSeconds:      getEnvInt("DEFAULT_TTL_SECONDS", 1800),
		MaxInstancesPerUser:    getEnvInt("MAX_INSTANCES_PER_USER", 3),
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

		Port: getEnv("PORT", "8080"),
	}

	// pwn/ssh の接続先ホストは未設定なら BASE_DOMAIN にフォールバックする
	// (web_shared のサブドメインルーティングとは別役割のため CONNECT_HOST を分離した)
	if cfg.ConnectHost == "" {
		cfg.ConnectHost = cfg.BaseDomain
	}

	 if !cfg.Debug {
        if cfg.JWTSecret == "changeme" {
            return nil, fmt.Errorf("JWT_SECRET must be changed from default in production (set DEBUG=true to bypass)")
        }
        if cfg.InternalAPIToken == "changeme" {
            return nil, fmt.Errorf("INTERNAL_API_TOKEN must be changed from default in production")
        }
    }


	return cfg, nil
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
