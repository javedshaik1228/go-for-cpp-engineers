// Package ratelimit is a per-key token bucket: each key (a merchant) may
// send burst requests at once, refilled at rate per second.
//
// It's implemented as GCRA (the generic cell rate algorithm), which behaves
// exactly like a token bucket but stores a single timestamp per key instead
// of a token count, in integer nanoseconds. An earlier float64 version
// refilled 0.1 tokens every 10ms and drifted: ten refills summed to just
// under 1.0, so requests that should pass were refused.
package ratelimit

import (
	"sync"
	"time"
)

// Limiter holds one bucket per key. It's safe for concurrent use.
//
// Buckets are created on first use and never removed, which is fine for a
// bounded key space like merchant IDs. For per-IP limits you'd evict idle
// keys: a bucket whose tat is in the past is full and carries no state.
type Limiter struct {
	interval time.Duration // time to earn one token: 1s / rate
	window   time.Duration // interval * burst: how far ahead tat may run

	mu  sync.Mutex
	tat map[string]time.Time // theoretical arrival time of the next request
}

// New returns a limiter allowing burst requests at once and rate per second
// sustained.
func New(rate float64, burst int) *Limiter {
	if rate <= 0 || burst < 1 {
		panic("ratelimit: rate must be positive and burst at least 1")
	}
	interval := time.Duration(float64(time.Second) / rate)
	return &Limiter{
		interval: interval,
		window:   interval * time.Duration(burst),
		tat:      make(map[string]time.Time),
	}
}

// Allow spends one token from key's bucket. When the bucket is empty it
// returns false and how long until a token is available (for Retry-After).
func (l *Limiter) Allow(key string) (bool, time.Duration) {
	now := time.Now() // carries a monotonic reading: wall-clock jumps don't matter
	l.mu.Lock()
	defer l.mu.Unlock()

	tat, ok := l.tat[key]
	if !ok || tat.Before(now) {
		tat = now // idle long enough: the bucket is full
	}
	next := tat.Add(l.interval)
	if ahead := next.Sub(now); ahead > l.window {
		return false, ahead - l.window
	}
	l.tat[key] = next
	return true, 0
}
