package quota

import (
	"context"
	"errors"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/ulule/limiter/v3"
	redisstore "github.com/ulule/limiter/v3/drivers/store/redis"
)

// ErrInvalidLimit is returned when a caller passes a negative quota limit.
var ErrInvalidLimit = errors.New("quota limit must be non-negative")

// monthlyKeyTTL outlives the longest calendar month. Callers put the month in
// the key, so a key only has to survive until its month ends.
const (
	monthlyKeyTTL    = 32 * 24 * time.Hour
	monthlyKeyPrefix = "screenshot-studio:meter"
	unclampedPeekCap = int64(1) << 40
)

// clampedRefundScript atomically subtracts ARGV[1] from KEYS[1], clamping the
// stored value at 0 while preserving its TTL so concurrent refunds cannot race
// to drive the Redis counter negative and mint phantom quota.
var clampedRefundScript = redis.NewScript(`
local cur = tonumber(redis.call("GET", KEYS[1]) or "0")
local delta = tonumber(ARGV[1])
if cur <= 0 or delta <= 0 then
	return 0
end
local next = cur - delta
if next < 0 then
	next = 0
end
local ttl = redis.call("PTTL", KEYS[1])
if ttl > 0 then
	redis.call("SET", KEYS[1], tostring(next), "PX", ttl)
else
	redis.call("SET", KEYS[1], tostring(next), "PX", tonumber(ARGV[2]))
end
return next
`)

// MonthlyUsage is one meter reading after an increment or a peek.
type MonthlyUsage struct {
	// Used is capped at the limit; the store reports remaining, not overage.
	Used      int64
	Remaining int64
	// Reached is true once usage is over the limit. A call that crosses the
	// limit is still recorded: the work it paid for has already happened.
	Reached bool
}

// MonthlyMeter meters calendar-month allowances such as AI credits,
// scheduled posts, and release emails. It uses github.com/ulule/limiter's
// Redis store, whose Lua script adds and sets expiry atomically, so
// concurrent web and worker processes never lose an increment.
type MonthlyMeter struct {
	store  limiter.Store
	client redis.UniversalClient
	prefix string
}

// MonthlyMeter shares the counter's Redis connection.
func (r *RedisCounter) MonthlyMeter() (*MonthlyMeter, error) {
	store, err := redisstore.NewStoreWithOptions(r.client, limiter.StoreOptions{
		Prefix:   monthlyKeyPrefix,
		MaxRetry: limiter.DefaultMaxRetry,
	})
	if err != nil {
		return nil, err
	}
	return &MonthlyMeter{store: store, client: r.client, prefix: monthlyKeyPrefix}, nil
}

// Meter adds amount to key and reads it against limit. An amount of 0 peeks
// without recording; a negative amount refunds work that did not happen,
// clamped so used usage never drops below zero.
func (m *MonthlyMeter) Meter(ctx context.Context, key string, amount, limit int64) (MonthlyUsage, error) {
	if limit < 0 {
		return MonthlyUsage{}, ErrInvalidLimit
	}
	rate := limiter.Rate{Period: monthlyKeyTTL, Limit: limit}
	var reading limiter.Context
	var err error
	switch {
	case amount == 0:
		reading, err = m.store.Peek(ctx, key, rate)
	case amount < 0:
		if m.client != nil {
			prefix := m.prefix
			if prefix == "" {
				prefix = monthlyKeyPrefix
			}
			res, evalErr := clampedRefundScript.Run(ctx, m.client, []string{prefix + ":" + key}, -amount, monthlyKeyTTL.Milliseconds()).Int64()
			if evalErr != nil {
				return MonthlyUsage{}, evalErr
			}
			used := min(max(res, 0), limit)
			remaining := max(limit-res, 0)
			return MonthlyUsage{Used: used, Remaining: remaining, Reached: res > limit}, nil
		}
		// In-memory limiter.Store fallback: peek with an unclamped ceiling so
		// multi-unit refunds and rejected overruns are never truncated to caller limit.
		peekLimit := max(limit, unclampedPeekCap)
		peekRate := limiter.Rate{Period: monthlyKeyTTL, Limit: peekLimit}
		current, peekErr := m.store.Peek(ctx, key, peekRate)
		if peekErr != nil {
			return MonthlyUsage{}, peekErr
		}
		currentUsed := max(peekLimit-current.Remaining, 0)
		if currentUsed == 0 {
			return MonthlyUsage{Used: 0, Remaining: limit, Reached: false}, nil
		}
		refund := min(-amount, currentUsed)
		reading, err = m.store.Increment(ctx, key, -refund, rate)
	default:
		reading, err = m.store.Increment(ctx, key, amount, rate)
	}
	if err != nil {
		return MonthlyUsage{}, err
	}
	used := max(limit-reading.Remaining, 0)
	remaining := min(reading.Remaining, limit)
	return MonthlyUsage{Used: used, Remaining: remaining, Reached: reading.Reached}, nil
}
