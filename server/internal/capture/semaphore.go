// Package capture includes cross-service browser concurrency governance so web
// design renders and backend authenticated captures share one bounded pool when
// targeting a shared browser provider account (for example Cloudflare Browser Run).
package capture

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	// SharedBrowserSlotKey is the Redis sorted-set key shared between Go capture
	// workers and the Next.js design renderer (score = lease expiry Unix ms).
	SharedBrowserSlotKey = "shots:browser:slots"
	defaultSlotTTL       = 4 * time.Minute
)

var acquireBrowserSlotScript = redis.NewScript(`
local key = KEYS[1]
local now_ms = tonumber(ARGV[1])
local exp_ms = tonumber(ARGV[2])
local limit = tonumber(ARGV[3])
local member = ARGV[4]
local ttl_ms = tonumber(ARGV[5])
redis.call('ZREMRANGEBYSCORE', key, '-inf', now_ms)
local count = redis.call('ZCARD', key)
if count >= limit then
  return 0
end
redis.call('ZADD', key, exp_ms, member)
redis.call('PEXPIRE', key, ttl_ms)
return 1
`)

var releaseBrowserSlotScript = redis.NewScript(`
return redis.call('ZREM', KEYS[1], ARGV[1])
`)

// BrowserSemaphore limits concurrent browser sessions across services.
type BrowserSemaphore interface {
	Acquire(ctx context.Context, leaseTTL time.Duration) (release func(), ok bool, err error)
}

// RedisBrowserSemaphore enforces a cross-service global browser concurrency cap
// using a Redis sorted set with per-lease expiration timestamps.
type RedisBrowserSemaphore struct {
	client *redis.Client
	key    string
	limit  int
	now    func() time.Time
}

// NewRedisBrowserSemaphore builds a semaphore backed by client. Limit <= 0
// defaults to PLATFORM_BROWSER_GLOBAL_CONCURRENCY (or 6).
func NewRedisBrowserSemaphore(client *redis.Client, limit int) *RedisBrowserSemaphore {
	if limit <= 0 {
		limit = globalBrowserLimitFromEnv()
	}
	return &RedisBrowserSemaphore{
		client: client,
		key:    SharedBrowserSlotKey,
		limit:  limit,
		now:    time.Now,
	}
}

func globalBrowserLimitFromEnv() int {
	if raw := strings.TrimSpace(os.Getenv("PLATFORM_BROWSER_GLOBAL_CONCURRENCY")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n >= 1 && n <= 64 {
			return n
		}
	}
	return 6
}

// Acquire attempts to claim one global browser slot for leaseTTL. Returns ok=false
// without error when all global slots are currently held.
func (s *RedisBrowserSemaphore) Acquire(ctx context.Context, leaseTTL time.Duration) (func(), bool, error) {
	if s == nil || s.client == nil || s.limit <= 0 {
		return func() {}, true, nil
	}
	if leaseTTL <= 0 {
		leaseTTL = defaultSlotTTL
	}
	var tokenBytes [12]byte
	_, _ = rand.Read(tokenBytes[:])
	member := "go:" + hex.EncodeToString(tokenBytes[:])
	nowMs := s.now().UnixMilli()
	expMs := nowMs + leaseTTL.Milliseconds()
	keyTTLMs := (leaseTTL + time.Minute).Milliseconds()

	res, err := acquireBrowserSlotScript.Run(ctx, s.client, []string{s.key}, nowMs, expMs, s.limit, member, keyTTLMs).Int()
	if err != nil {
		return nil, false, err
	}
	if res != 1 {
		return nil, false, nil
	}
	released := false
	release := func() {
		if released {
			return
		}
		released = true
		relCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = releaseBrowserSlotScript.Run(relCtx, s.client, []string{s.key}, member).Err()
	}
	return release, true, nil
}
