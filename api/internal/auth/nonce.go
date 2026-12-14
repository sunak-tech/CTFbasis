package auth

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

const ssoNonceKeyPrefix = "sso:nonce:"

// NonceStore は SSO リクエストのワンタイム nonce を原子的に消費するための抽象。
// 初回利用時は (true, nil)、使用済みの場合は (false, nil)、
// バックエンド障害時は (false, err) を返す。
type NonceStore interface {
	Consume(ctx context.Context, nonce string, ttl time.Duration) (bool, error)
}

// RedisNonceStore は Redis の SET ... NX EX で nonce のリプレイを防止する実装。
type RedisNonceStore struct {
	client redis.UniversalClient
}

func NewRedisNonceStore(client redis.UniversalClient) *RedisNonceStore {
	return &RedisNonceStore{client: client}
}

func (s *RedisNonceStore) Consume(ctx context.Context, nonce string, ttl time.Duration) (bool, error) {
	if s == nil || s.client == nil {
		return false, errors.New("nonce store redis client is nil")
	}
	if strings.TrimSpace(nonce) == "" {
		return false, errors.New("nonce must not be empty")
	}
	return s.client.SetNX(ctx, ssoNonceKeyPrefix+nonce, "1", ttl).Result()
}
