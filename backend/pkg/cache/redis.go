package cache

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
)

// RedisOptions configures RedisStore without creating an import cycle on internal/config.
type RedisOptions struct {
	Addr     string
	Password string
	DB       int
	Prefix   string
}

// RedisStore is a go-redis/v9 implementation of Store for horizontally scaled deployments.
type RedisStore struct {
	client *redis.Client
	prefix string
}

// NewRedisStore creates a RedisStore and verifies connectivity if ping is true.
func NewRedisStore(opts RedisOptions) *RedisStore {
	addr := opts.Addr
	if addr == "" {
		addr = "127.0.0.1:6379"
	}
	client := redis.NewClient(&redis.Options{
		Addr:     addr,
		Password: opts.Password,
		DB:       opts.DB,
	})
	return &RedisStore{
		client: client,
		prefix: opts.Prefix,
	}
}

// Ping verifies Redis connectivity.
func (r *RedisStore) Ping(ctx context.Context) error {
	return r.client.Ping(ctx).Err()
}

// Client returns the underlying go-redis client for advanced operations.
func (r *RedisStore) Client() *redis.Client {
	return r.client
}

func (r *RedisStore) k(key string) string {
	return r.prefix + key
}

func (r *RedisStore) ks(keys []string) []string {
	out := make([]string, len(keys))
	for i, k := range keys {
		out[i] = r.prefix + k
	}
	return out
}

var (
	redisLuaGetDel        = redis.NewScript(`local v = redis.call("GET", KEYS[1]); if v ~= false then redis.call("DEL", KEYS[1]); end; return v`)
	redisLuaCompareAndDel = redis.NewScript(`local v = redis.call("GET", KEYS[1]); if v == ARGV[1] then redis.call("DEL", KEYS[1]); return 1; end; return 0`)
)

func (r *RedisStore) Get(ctx context.Context, key string) (string, bool, error) {
	val, err := r.client.Get(ctx, r.k(key)).Result()
	if errors.Is(err, redis.Nil) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return val, true, nil
}

// GetDel atomically fetches and removes key using Redis GETDEL (with atomic Lua fallback for Redis < 6.2).
func (r *RedisStore) GetDel(ctx context.Context, key string) (string, bool, error) {
	fk := r.k(key)
	val, err := r.client.GetDel(ctx, fk).Result()
	if err == nil {
		return val, true, nil
	}
	if errors.Is(err, redis.Nil) {
		return "", false, nil
	}
	if strings.Contains(strings.ToLower(err.Error()), "unknown command") {
		res, luaErr := redisLuaGetDel.Run(ctx, r.client, []string{fk}).Result()
		if errors.Is(luaErr, redis.Nil) || res == nil {
			return "", false, nil
		}
		if luaErr != nil {
			return "", false, luaErr
		}
		if s, ok := res.(string); ok {
			return s, true, nil
		}
		return "", false, nil
	}
	return "", false, err
}

// CompareAndDel atomically verifies a string key equals expected and deletes it in one Redis Lua transaction.
func (r *RedisStore) CompareAndDel(ctx context.Context, key, expected string) (bool, error) {
	res, err := redisLuaCompareAndDel.Run(ctx, r.client, []string{r.k(key)}, expected).Int64()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			return false, nil
		}
		return false, err
	}
	return res == 1, nil
}

func (r *RedisStore) Set(ctx context.Context, key string, value string, ttl time.Duration) error {
	return r.client.Set(ctx, r.k(key), value, ttl).Err()
}

func (r *RedisStore) SetNX(ctx context.Context, key string, value string, ttl time.Duration) (bool, error) {
	return r.client.SetNX(ctx, r.k(key), value, ttl).Result()
}

func (r *RedisStore) Del(ctx context.Context, keys ...string) error {
	if len(keys) == 0 {
		return nil
	}
	return r.client.Del(ctx, r.ks(keys)...).Err()
}

func (r *RedisStore) Incr(ctx context.Context, key string) (int64, error) {
	return r.client.Incr(ctx, r.k(key)).Result()
}

func (r *RedisStore) IncrBy(ctx context.Context, key string, delta int64) (int64, error) {
	return r.client.IncrBy(ctx, r.k(key), delta).Result()
}

func (r *RedisStore) Expire(ctx context.Context, key string, ttl time.Duration) error {
	return r.client.Expire(ctx, r.k(key), ttl).Err()
}

func (r *RedisStore) TTL(ctx context.Context, key string) (time.Duration, error) {
	return r.client.TTL(ctx, r.k(key)).Result()
}

func (r *RedisStore) HSet(ctx context.Context, key string, values ...any) error {
	return r.client.HSet(ctx, r.k(key), values...).Err()
}

func (r *RedisStore) HGet(ctx context.Context, key, field string) (string, bool, error) {
	val, err := r.client.HGet(ctx, r.k(key), field).Result()
	if errors.Is(err, redis.Nil) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return val, true, nil
}

func (r *RedisStore) HGetAll(ctx context.Context, key string) (map[string]string, error) {
	return r.client.HGetAll(ctx, r.k(key)).Result()
}

func (r *RedisStore) HDel(ctx context.Context, key string, fields ...string) error {
	if len(fields) == 0 {
		return nil
	}
	return r.client.HDel(ctx, r.k(key), fields...).Err()
}

func (r *RedisStore) HKeys(ctx context.Context, key string) ([]string, error) {
	return r.client.HKeys(ctx, r.k(key)).Result()
}

func (r *RedisStore) SAdd(ctx context.Context, key string, members ...string) error {
	if len(members) == 0 {
		return nil
	}
	args := make([]any, len(members))
	for i, m := range members {
		args[i] = m
	}
	return r.client.SAdd(ctx, r.k(key), args...).Err()
}

func (r *RedisStore) SRem(ctx context.Context, key string, members ...string) error {
	if len(members) == 0 {
		return nil
	}
	args := make([]any, len(members))
	for i, m := range members {
		args[i] = m
	}
	return r.client.SRem(ctx, r.k(key), args...).Err()
}

func (r *RedisStore) SPop(ctx context.Context, key string) (string, bool, error) {
	val, err := r.client.SPop(ctx, r.k(key)).Result()
	if errors.Is(err, redis.Nil) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return val, true, nil
}

func (r *RedisStore) SPopN(ctx context.Context, key string, count int64) ([]string, error) {
	if count <= 0 {
		return []string{}, nil
	}
	vals, err := r.client.SPopN(ctx, r.k(key), count).Result()
	if errors.Is(err, redis.Nil) {
		return []string{}, nil
	}
	return vals, err
}

func (r *RedisStore) SMembers(ctx context.Context, key string) ([]string, error) {
	return r.client.SMembers(ctx, r.k(key)).Result()
}

func (r *RedisStore) Publish(ctx context.Context, channel string, payload string) error {
	return r.client.Publish(ctx, r.k(channel), payload).Err()
}

type redisSub struct {
	pubsub *redis.PubSub
	ch     chan Message
	prefix string
	once   sync.Once
}

func (s *redisSub) Channel() <-chan Message {
	return s.ch
}

func (s *redisSub) Close() error {
	var err error
	s.once.Do(func() {
		err = s.pubsub.Close()
	})
	return err
}

func (r *RedisStore) Subscribe(ctx context.Context, channels ...string) (Subscription, error) {
	prefixed := r.ks(channels)
	ps := r.client.Subscribe(ctx, prefixed...)
	if _, err := ps.Receive(ctx); err != nil {
		_ = ps.Close()
		return nil, err
	}

	sub := &redisSub{
		pubsub: ps,
		ch:     make(chan Message, 64),
		prefix: r.prefix,
	}

	go func() {
		defer close(sub.ch)
		rawCh := ps.Channel()
		for msg := range rawCh {
			chName := strings.TrimPrefix(msg.Channel, sub.prefix)
			select {
			case sub.ch <- Message{Channel: chName, Payload: msg.Payload}:
			default:
			}
		}
	}()

	return sub, nil
}

func (r *RedisStore) Close() error {
	return r.client.Close()
}
