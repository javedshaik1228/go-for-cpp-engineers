package ratelimit

import (
	"context"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/redis/go-redis/v9"
)

// gcra is the same algorithm as Limiter.Allow, run inside Redis so every
// replica spends from one bucket per key. The script reads Redis's clock
// (TIME), not the caller's: replicas' clocks disagree, Redis has only one.
// Lua numbers are doubles, exact up to 2^53, so times are microseconds
// and stored with %.0f (tostring would round them to 14 digits).
//
// KEYS[1] = bucket, ARGV[1] = interval in µs, ARGV[2] = window in µs.
// Returns {1, 0} when allowed, {0, retry µs} when not.
var gcra = redis.NewScript(`
local t = redis.call('TIME')
local now = tonumber(t[1]) * 1000000 + tonumber(t[2])
local interval = tonumber(ARGV[1])
local window = tonumber(ARGV[2])
local tat = tonumber(redis.call('GET', KEYS[1]) or '0')
if tat < now then tat = now end
local nxt = tat + interval
local ahead = nxt - now
if ahead > window then
  return {0, ahead - window}
end
redis.call('SET', KEYS[1], string.format('%.0f', nxt), 'PX', math.ceil(ahead / 1000) + 1)
return {1, 0}
`)

// Redis is a limiter whose buckets live in Redis, shared by every replica.
type Redis struct {
	rdb      redis.Scripter
	prefix   string
	interval time.Duration
	window   time.Duration
}

// NewRedis returns a shared limiter allowing burst requests at once and
// rate per second, per key, across all replicas. Keys are stored under
// prefix.
func NewRedis(rdb redis.Scripter, prefix string, rate float64, burst int) *Redis {
	if rate <= 0 || burst < 1 {
		panic("ratelimit: rate must be positive and burst at least 1")
	}
	interval := time.Duration(float64(time.Second) / rate)
	return &Redis{rdb: rdb, prefix: prefix, interval: interval, window: interval * time.Duration(burst)}
}

// Allow spends one token from key's shared bucket, in one round trip.
func (r *Redis) Allow(ctx context.Context, key string) (bool, time.Duration, error) {
	res, err := gcra.Run(ctx, r.rdb, []string{r.prefix + key},
		r.interval.Microseconds(), r.window.Microseconds()).Int64Slice()
	if err != nil {
		return false, 0, fmt.Errorf("ratelimit: redis: %w", err)
	}
	if len(res) != 2 {
		return false, 0, fmt.Errorf("ratelimit: redis returned %v", res)
	}
	return res[0] == 1, time.Duration(res[1]) * time.Microsecond, nil
}

// Remote is a limiter shared between replicas, such as Redis.
type Remote interface {
	Allow(ctx context.Context, key string) (bool, time.Duration, error)
}

// Distributed asks the shared limiter and, when it can't answer in time,
// falls back to a local limiter sized to this replica's share of the rate
// (rate / replicas). Failing open would let a Redis outage remove every
// limit; failing closed would turn it into a payd outage. The local share
// keeps the total close to the limit either way.
type Distributed struct {
	Remote  Remote
	Local   *Limiter      // this replica's share
	Timeout time.Duration // per call to Remote; default 50ms

	fallbacks atomic.Int64
}

// Allow has the signature of Limiter.Allow, so the HTTP middleware takes
// either.
func (d *Distributed) Allow(key string) (bool, time.Duration) {
	timeout := d.Timeout
	if timeout <= 0 {
		timeout = 50 * time.Millisecond
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	ok, retry, err := d.Remote.Allow(ctx, key)
	if err == nil {
		return ok, retry
	}
	d.fallbacks.Add(1)
	return d.Local.Allow(key)
}

// Fallbacks counts the calls the local limiter answered. Export it as a
// metric: a rising count means Redis is struggling.
func (d *Distributed) Fallbacks() int64 { return d.fallbacks.Load() }
