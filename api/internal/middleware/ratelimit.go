package middleware

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/redis/go-redis/v9"
)

// RateLimitStore はレート制限カウンタのバックエンド抽象。
type RateLimitStore interface {
	Allow(ctx context.Context, key string, limit int, window time.Duration) (allowed bool, retryAfter time.Duration, err error)
}

// fixedWindowScript は INCR と初回 PEXPIRE を原子的に実行する Lua スクリプト。
var fixedWindowScript = redis.NewScript(`
local current = redis.call("INCR", KEYS[1])
if current == 1 then
  redis.call("PEXPIRE", KEYS[1], ARGV[1])
end
local ttl = redis.call("PTTL", KEYS[1])
return {current, ttl}
`)

type RedisRateLimitStore struct {
	client redis.UniversalClient
}

func NewRedisRateLimitStore(client redis.UniversalClient) *RedisRateLimitStore {
	return &RedisRateLimitStore{client: client}
}

// NewRedisClient は REDIS_URL と任意の REDIS_PASSWORD から Redis クライアントを生成する。
func NewRedisClient(redisURL, password string) (*redis.Client, error) {
	if strings.TrimSpace(redisURL) == "" {
		return nil, nil
	}
	opts, err := redis.ParseURL(redisURL)
	if err != nil {
		return nil, fmt.Errorf("parse REDIS_URL: %w", err)
	}
	if password != "" {
		opts.Password = password
	}
	opts.DialTimeout = 2 * time.Second
	opts.ReadTimeout = 2 * time.Second
	opts.WriteTimeout = 2 * time.Second
	return redis.NewClient(opts), nil
}

func (s *RedisRateLimitStore) Allow(ctx context.Context, key string, limit int, window time.Duration) (bool, time.Duration, error) {
	if s == nil || s.client == nil || limit <= 0 {
		return true, 0, nil
	}
	res, err := fixedWindowScript.Run(ctx, s.client, []string{key}, window.Milliseconds()).Int64Slice()
	if err != nil {
		return false, 0, err
	}
	if len(res) < 2 {
		return true, 0, nil
	}
	count := res[0]
	ttlMs := res[1]
	if count > int64(limit) {
		retryAfter := time.Duration(ttlMs) * time.Millisecond
		if retryAfter < time.Second {
			retryAfter = time.Second
		}
		return false, retryAfter, nil
	}
	return true, 0, nil
}

// KeyByClientIP はクライアント IP をキーにする（認証前エンドポイント向け）。
func KeyByClientIP(c echo.Context) string {
	return c.RealIP()
}

// KeyByUserIDOrIP は JWT 認証済みユーザー ID（未設定時は IP）をキーにする。
func KeyByUserIDOrIP(c echo.Context) string {
	if userID, ok := c.Get(CtxUserID).(string); ok && userID != "" {
		return userID
	}
	return c.RealIP()
}

// RateLimit は指定ウィンドウ内のリクエスト数を制限する Echo ミドルウェア。
// store が nil または limit <= 0 の場合は無効（透過）。
// バックエンド（Redis）が一時障害を起こした場合は Fail-Open でログ警告し、
// 大会全体の停止を防ぐ。
func RateLimit(store RateLimitStore, prefix string, limit int, window time.Duration, keyFunc func(echo.Context) string) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			if store == nil || limit <= 0 {
				return next(c)
			}
			subject := keyFunc(c)
			if subject == "" {
				subject = "unknown"
			}
			key := fmt.Sprintf("rl:%s:%s", prefix, subject)
			allowed, retryAfter, err := store.Allow(c.Request().Context(), key, limit, window)
			if err != nil {
				slog.Warn("rate limit backend error (fail-open)", "prefix", prefix, "err", err)
				return next(c)
			}
			if !allowed {
				secs := int(retryAfter.Seconds())
				if secs < 1 {
					secs = 1
				}
				c.Response().Header().Set("Retry-After", strconv.Itoa(secs))
				return echo.NewHTTPError(http.StatusTooManyRequests, "rate limit exceeded; please retry later")
			}
			return next(c)
		}
	}
}
