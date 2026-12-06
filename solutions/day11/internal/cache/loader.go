package cache

import (
	"context"
	"hash/maphash"
	"time"

	"golang.org/x/sync/singleflight"
)

// Cache is what a Loader fills: an *LRU[string, V] or a *Sharded[V].
type Cache[V any] interface {
	Get(key string) (V, bool)
	Set(key string, v V)
	Delete(key string) bool
}

// Loader returns cached values and loads missing ones. Concurrent misses
// for the same key share one call to load (singleflight), which is what
// protects the source from a stampede when a hot key expires.
type Loader[V any] struct {
	cache Cache[V]
	load  func(ctx context.Context, key string) (V, error)
	group singleflight.Group
}

// NewLoader wraps c. Errors from load are returned to every waiting caller
// and are not cached.
func NewLoader[V any](c Cache[V], load func(ctx context.Context, key string) (V, error)) *Loader[V] {
	return &Loader[V]{cache: c, load: load}
}

// Get returns the value for key, loading and caching it on a miss.
func (l *Loader[V]) Get(ctx context.Context, key string) (V, error) {
	if v, ok := l.cache.Get(key); ok {
		return v, nil
	}
	// The load runs on behalf of every caller waiting for this key, so it
	// must not die because the first caller gave up: detach it from that
	// caller's cancellation (keeping its values, like trace IDs), and let
	// each caller wait with its own ctx below.
	loadCtx := context.WithoutCancel(ctx)
	ch := l.group.DoChan(key, func() (any, error) {
		v, err := l.load(loadCtx, key)
		if err != nil {
			return nil, err
		}
		l.cache.Set(key, v)
		return v, nil
	})
	var zero V
	select {
	case r := <-ch:
		if r.Err != nil {
			return zero, r.Err
		}
		return r.Val.(V), nil
	case <-ctx.Done():
		return zero, ctx.Err()
	}
}

// Forget removes key from the cache, so the next Get loads it again.
func (l *Loader[V]) Forget(key string) {
	l.cache.Delete(key)
	l.group.Forget(key)
}

// Sharded spreads keys over several LRUs by hash, so concurrent callers
// mostly take different locks. Capacity and LRU order are per shard.
type Sharded[V any] struct {
	shards []*LRU[string, V]
	mask   uint64
	seed   maphash.Seed
}

// NewSharded returns a cache with shards (rounded up to a power of two)
// LRUs of perShard entries each.
func NewSharded[V any](shards, perShard int, ttl time.Duration) *Sharded[V] {
	n := 1
	for n < shards {
		n <<= 1
	}
	s := &Sharded[V]{shards: make([]*LRU[string, V], n), mask: uint64(n - 1), seed: maphash.MakeSeed()}
	for i := range s.shards {
		s.shards[i] = NewLRU[string, V](perShard, ttl, nil)
	}
	return s
}

func (s *Sharded[V]) shard(key string) *LRU[string, V] {
	return s.shards[maphash.String(s.seed, key)&s.mask]
}

func (s *Sharded[V]) Get(key string) (V, bool) { return s.shard(key).Get(key) }
func (s *Sharded[V]) Set(key string, v V)      { s.shard(key).Set(key, v) }
func (s *Sharded[V]) Delete(key string) bool   { return s.shard(key).Delete(key) }

// Len is the total over all shards.
func (s *Sharded[V]) Len() int {
	n := 0
	for _, sh := range s.shards {
		n += sh.Len()
	}
	return n
}
