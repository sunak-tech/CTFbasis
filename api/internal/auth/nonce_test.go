package auth

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

type stubRedisSetNXClient struct {
	redis.UniversalClient
	seen     map[string]time.Duration
	lastKey  string
	lastVal  any
	lastTTL  time.Duration
	forceErr error
}

func (s *stubRedisSetNXClient) SetNX(ctx context.Context, key string, value any, expiration time.Duration) *redis.BoolCmd {
	s.lastKey = key
	s.lastVal = value
	s.lastTTL = expiration
	if s.forceErr != nil {
		return redis.NewBoolResult(false, s.forceErr)
	}
	if s.seen == nil {
		s.seen = make(map[string]time.Duration)
	}
	if _, exists := s.seen[key]; exists {
		return redis.NewBoolResult(false, nil)
	}
	s.seen[key] = expiration
	return redis.NewBoolResult(true, nil)
}

func TestRedisNonceStore_Consume(t *testing.T) {
	ctx := context.Background()
	ttl := 300 * time.Second

	t.Run("first consume succeeds and second consume returns false with prefixed key", func(t *testing.T) {
		client := &stubRedisSetNXClient{}
		store := NewRedisNonceStore(client)

		ok, err := store.Consume(ctx, "0123456789abcdef", ttl)
		if err != nil {
			t.Fatalf("first Consume unexpected error: %v", err)
		}
		if !ok {
			t.Fatal("first Consume expected true, got false")
		}
		if client.lastKey != "sso:nonce:0123456789abcdef" {
			t.Fatalf("redis key = %q, want %q", client.lastKey, "sso:nonce:0123456789abcdef")
		}
		if client.lastTTL != ttl {
			t.Fatalf("redis ttl = %v, want %v", client.lastTTL, ttl)
		}

		ok, err = store.Consume(ctx, "0123456789abcdef", ttl)
		if err != nil {
			t.Fatalf("second Consume unexpected error: %v", err)
		}
		if ok {
			t.Fatal("second Consume expected false (replay), got true")
		}
	})

	t.Run("redis error propagates for fail-closed handling", func(t *testing.T) {
		client := &stubRedisSetNXClient{forceErr: errors.New("connection refused")}
		store := NewRedisNonceStore(client)

		ok, err := store.Consume(ctx, "0123456789abcdef", ttl)
		if err == nil {
			t.Fatal("expected error from Consume, got nil")
		}
		if ok {
			t.Fatal("expected consumed=false on error")
		}
	})

	t.Run("nil client or empty nonce returns error", func(t *testing.T) {
		var nilStore *RedisNonceStore
		if ok, err := nilStore.Consume(ctx, "0123456789abcdef", ttl); err == nil || ok {
			t.Fatalf("nil store: got ok=%v err=%v, want false, non-nil error", ok, err)
		}
		emptyStore := NewRedisNonceStore(nil)
		if ok, err := emptyStore.Consume(ctx, "0123456789abcdef", ttl); err == nil || ok {
			t.Fatalf("nil client: got ok=%v err=%v, want false, non-nil error", ok, err)
		}
		validStore := NewRedisNonceStore(&stubRedisSetNXClient{})
		if ok, err := validStore.Consume(ctx, "   ", ttl); err == nil || ok {
			t.Fatalf("empty nonce: got ok=%v err=%v, want false, non-nil error", ok, err)
		}
	})
}
