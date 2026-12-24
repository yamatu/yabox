package middleware

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"yabox/pkg/cache"
	"yabox/pkg/resp"
)

// RateLimiter implements a sliding-window counter backed by cache.Store
// (identical semantics across MemoryStore and RedisStore).
type RateLimiter struct {
	store cache.Store
}

// NewRateLimiter constructs a RateLimiter backed by store.
func NewRateLimiter(store cache.Store) *RateLimiter {
	return &RateLimiter{store: store}
}

// Allow checks and increments the sliding-window counter for key.
// Returns (allowed, remaining, retryAfter, err).
func (rl *RateLimiter) Allow(ctx context.Context, key string, limit int, window time.Duration) (bool, int, time.Duration, error) {
	if rl == nil || rl.store == nil || limit <= 0 || window <= 0 {
		return true, limit, 0, nil
	}

	now := time.Now().UTC()
	winSec := int64(window / time.Second)
	if winSec <= 0 {
		winSec = 1
	}
	nowSec := now.Unix()
	curBucket := nowSec / winSec
	prevBucket := curBucket - 1

	elapsed := time.Duration(now.UnixNano()-(curBucket*winSec*int64(time.Second)))
	weight := 1.0 - float64(elapsed)/float64(window)
	if weight < 0 {
		weight = 0
	}

	prevKey := fmt.Sprintf("rl:%s:%d", key, prevBucket)
	curKey := fmt.Sprintf("rl:%s:%d", key, curBucket)

	var prevCount int64
	if raw, ok, err := rl.store.Get(ctx, prevKey); err == nil && ok {
		prevCount, _ = strconv.ParseInt(raw, 10, 64)
	}

	curCount, err := rl.store.Incr(ctx, curKey)
	if err != nil {
		return false, 0, 0, err
	}
	if curCount == 1 {
		_ = rl.store.Expire(ctx, curKey, window*2)
	}

	estimated := float64(prevCount)*weight + float64(curCount)
	if estimated > float64(limit) {
		retryAfter := window - elapsed
		if retryAfter < time.Second {
			retryAfter = time.Second
		}
		return false, 0, retryAfter, nil
	}

	rem := limit - int(math.Ceil(estimated))
	if rem < 0 {
		rem = 0
	}
	return true, rem, 0, nil
}

// ByIP rate limits requests per client IP address.
func (rl *RateLimiter) ByIP(prefix string, limit int, window time.Duration) gin.HandlerFunc {
	return rl.ByKey(prefix, limit, window, func(c *gin.Context) string {
		return c.ClientIP()
	})
}

// ByEmail rate limits requests keyed by a normalized email extractor.
// If keyFn returns empty string, falls back to client IP.
func (rl *RateLimiter) ByEmail(prefix string, limit int, window time.Duration, emailFn func(*gin.Context) string) gin.HandlerFunc {
	return rl.ByKey(prefix, limit, window, func(c *gin.Context) string {
		if emailFn != nil {
			if e := strings.ToLower(strings.TrimSpace(emailFn(c))); e != "" {
				return e
			}
		}
		return c.ClientIP()
	})
}

// ByKey rate limits requests by an arbitrary key extraction function.
func (rl *RateLimiter) ByKey(prefix string, limit int, window time.Duration, keyFn func(*gin.Context) string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if rl == nil || rl.store == nil || limit <= 0 || window <= 0 {
			c.Next()
			return
		}
		subject := ""
		if keyFn != nil {
			subject = strings.TrimSpace(keyFn(c))
		}
		if subject == "" {
			subject = c.ClientIP()
		}
		cacheKey := prefix + ":" + subject

		allowed, _, retryAfter, err := rl.Allow(c.Request.Context(), cacheKey, limit, window)
		if err != nil {
			// Fail open on transient cache errors to avoid locking out legitimate traffic.
			c.Next()
			return
		}
		if !allowed {
			sec := int(math.Ceil(retryAfter.Seconds()))
			if sec < 1 {
				sec = 1
			}
			c.Header("Retry-After", strconv.Itoa(sec))
			resp.TooManyRequests(c, "Too many requests")
			c.Abort()
			return
		}
		c.Next()
	}
}
