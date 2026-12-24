package cache

import (
	"context"
	"time"
)

// Message represents a Pub/Sub payload received from a channel.
type Message struct {
	Channel string
	Payload string
}

// Subscription represents an active Pub/Sub subscription.
type Subscription interface {
	Channel() <-chan Message
	Close() error
}

// Store is the unified cache, hash, set, and pub/sub interface implemented
// identically by MemoryStore (standalone) and RedisStore (clustered/HA).
type Store interface {
	Get(ctx context.Context, key string) (string, bool, error)
	GetDel(ctx context.Context, key string) (string, bool, error)
	CompareAndDel(ctx context.Context, key, expected string) (bool, error)
	Set(ctx context.Context, key string, value string, ttl time.Duration) error
	SetNX(ctx context.Context, key string, value string, ttl time.Duration) (bool, error)
	Del(ctx context.Context, keys ...string) error
	Incr(ctx context.Context, key string) (int64, error)
	IncrBy(ctx context.Context, key string, delta int64) (int64, error)
	Expire(ctx context.Context, key string, ttl time.Duration) error
	TTL(ctx context.Context, key string) (time.Duration, error)

	HSet(ctx context.Context, key string, values ...any) error
	HGet(ctx context.Context, key, field string) (string, bool, error)
	HGetAll(ctx context.Context, key string) (map[string]string, error)
	HDel(ctx context.Context, key string, fields ...string) error
	HKeys(ctx context.Context, key string) ([]string, error)

	SAdd(ctx context.Context, key string, members ...string) error
	SRem(ctx context.Context, key string, members ...string) error
	SPop(ctx context.Context, key string) (string, bool, error)
	SPopN(ctx context.Context, key string, count int64) ([]string, error)
	SMembers(ctx context.Context, key string) ([]string, error)

	Publish(ctx context.Context, channel string, payload string) error
	Subscribe(ctx context.Context, channels ...string) (Subscription, error)

	Close() error
}
