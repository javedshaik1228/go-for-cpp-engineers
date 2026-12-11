// Package ttlcache is a live-coding classic: a concurrent map whose entries
// expire, with a background janitor that must stop cleanly.
package ttlcache

import (
	"sync"
	"time"
)

type entry[V any] struct {
	value   V
	expires time.Time
}

// Cache maps keys to values that expire ttl after they're set. It's safe
// for concurrent use. Call Close to stop the janitor goroutine.
type Cache[K comparable, V any] struct {
	ttl time.Duration

	mu sync.RWMutex
	m  map[K]entry[V]

	stop     chan struct{}
	done     chan struct{}
	stopOnce sync.Once
}

// New returns a cache whose janitor removes expired entries every sweep.
func New[K comparable, V any](ttl, sweep time.Duration) *Cache[K, V] {
	c := &Cache[K, V]{
		ttl:  ttl,
		m:    make(map[K]entry[V]),
		stop: make(chan struct{}),
		done: make(chan struct{}),
	}
	go c.janitor(sweep)
	return c
}

// Set stores v under k until the TTL passes, replacing any earlier value.
func (c *Cache[K, V]) Set(k K, v V) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.m[k] = entry[V]{value: v, expires: time.Now().Add(c.ttl)}
}

// Get returns k's value if it's there and not expired. An expired entry is
// invisible at once, whether or not the janitor has removed it yet.
func (c *Cache[K, V]) Get(k K) (V, bool) {
	c.mu.RLock()
	e, ok := c.m[k]
	c.mu.RUnlock()
	if !ok || !time.Now().Before(e.expires) {
		var zero V
		return zero, false
	}
	return e.value, true
}

// Delete removes k.
func (c *Cache[K, V]) Delete(k K) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.m, k)
}

// Len returns how many entries are stored, expired ones the janitor hasn't
// removed yet included.
func (c *Cache[K, V]) Len() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return len(c.m)
}

// Close stops the janitor and waits for it. Calling it again does nothing.
func (c *Cache[K, V]) Close() {
	c.stopOnce.Do(func() { close(c.stop) })
	<-c.done
}

func (c *Cache[K, V]) janitor(sweep time.Duration) {
	defer close(c.done)
	t := time.NewTicker(sweep)
	defer t.Stop()
	for {
		select {
		case <-c.stop:
			return
		case <-t.C:
			c.removeExpired()
		}
	}
}

func (c *Cache[K, V]) removeExpired() {
	now := time.Now()
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, e := range c.m {
		if !now.Before(e.expires) {
			delete(c.m, k) // deleting while ranging over a map is allowed
		}
	}
}
