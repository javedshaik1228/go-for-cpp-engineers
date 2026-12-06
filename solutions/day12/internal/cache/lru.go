// Package cache provides a thread-safe LRU cache with per-entry TTL, a
// sharded variant for read-heavy concurrency, and a Loader that fills
// either one on a miss with singleflight so a stampede of misses for the
// same key costs one load.
package cache

import (
	"container/list"
	"sync"
	"time"
)

// LRU is a size-bounded, least-recently-used cache whose entries also
// expire TTL after they're set. It's safe for concurrent use.
//
// Get moves an entry to the front, so even reads mutate the list: that's
// why LRU uses a plain Mutex, not an RWMutex.
type LRU[K comparable, V any] struct {
	mu      sync.Mutex
	cap     int
	ttl     time.Duration
	ll      *list.List // front is most recently used; elements hold *entry[K, V]
	items   map[K]*list.Element
	onEvict func(K, V)
}

type entry[K comparable, V any] struct {
	key     K
	val     V
	expires time.Time
}

// NewLRU returns a cache holding at most capacity entries. ttl <= 0 means
// entries never expire. onEvict, if non-nil, is called for entries removed
// because of capacity or expiry (not for Delete), outside the lock.
func NewLRU[K comparable, V any](capacity int, ttl time.Duration, onEvict func(K, V)) *LRU[K, V] {
	if capacity < 1 {
		panic("cache: capacity must be at least 1")
	}
	return &LRU[K, V]{
		cap:     capacity,
		ttl:     ttl,
		ll:      list.New(),
		items:   make(map[K]*list.Element, capacity),
		onEvict: onEvict,
	}
}

// Get returns the value for k if present and not expired.
func (c *LRU[K, V]) Get(k K) (V, bool) {
	var zero V
	c.mu.Lock()
	el, ok := c.items[k]
	if !ok {
		c.mu.Unlock()
		return zero, false
	}
	e := el.Value.(*entry[K, V])
	if c.ttl > 0 && !time.Now().Before(e.expires) {
		c.removeElement(el)
		c.mu.Unlock()
		c.evicted(e) // never call user code while holding the lock
		return zero, false
	}
	c.ll.MoveToFront(el)
	// Copy the value while still holding the lock: Set updates entries in
	// place, so reading e.val after Unlock is a data race (-race finds it).
	v := e.val
	c.mu.Unlock()
	return v, true
}

// Set inserts or replaces the value for k and resets its TTL.
func (c *LRU[K, V]) Set(k K, v V) {
	var expires time.Time
	if c.ttl > 0 {
		expires = time.Now().Add(c.ttl)
	}
	c.mu.Lock()
	if el, ok := c.items[k]; ok {
		e := el.Value.(*entry[K, V])
		e.val, e.expires = v, expires
		c.ll.MoveToFront(el)
		c.mu.Unlock()
		return
	}
	c.items[k] = c.ll.PushFront(&entry[K, V]{key: k, val: v, expires: expires})
	var victim *entry[K, V]
	if c.ll.Len() > c.cap {
		oldest := c.ll.Back()
		victim = oldest.Value.(*entry[K, V])
		c.removeElement(oldest)
	}
	c.mu.Unlock()
	if victim != nil {
		c.evicted(victim)
	}
}

// Delete removes k and reports whether it was present.
func (c *LRU[K, V]) Delete(k K) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.items[k]
	if ok {
		c.removeElement(el)
	}
	return ok
}

// Len returns the number of entries, including expired ones not yet
// removed (expiry is lazy: an entry goes on its next Get).
func (c *LRU[K, V]) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ll.Len()
}

func (c *LRU[K, V]) removeElement(el *list.Element) {
	c.ll.Remove(el)
	delete(c.items, el.Value.(*entry[K, V]).key)
}

func (c *LRU[K, V]) evicted(e *entry[K, V]) {
	if c.onEvict != nil {
		c.onEvict(e.key, e.val)
	}
}
