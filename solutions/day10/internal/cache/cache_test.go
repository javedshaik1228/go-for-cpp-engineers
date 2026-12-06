package cache_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"go.uber.org/goleak"

	"example.com/payd/internal/cache"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

func TestLRUEvictsLeastRecentlyUsed(t *testing.T) {
	var evicted []string
	c := cache.NewLRU[string, int](3, 0, func(k string, _ int) { evicted = append(evicted, k) })
	c.Set("a", 1)
	c.Set("b", 2)
	c.Set("c", 3)
	if _, ok := c.Get("a"); !ok { // a becomes most recent: b is now the oldest
		t.Fatal("a missing")
	}
	c.Set("d", 4)  // evicts b
	c.Set("c", 30) // update moves c to the front, no eviction
	c.Set("e", 5)  // evicts a

	if !slices.Equal(evicted, []string{"b", "a"}) {
		t.Errorf("evicted %v, want [b a]", evicted)
	}
	if v, ok := c.Get("c"); !ok || v != 30 {
		t.Errorf("Get(c) = %v, %v", v, ok)
	}
	for _, k := range []string{"a", "b"} {
		if _, ok := c.Get(k); ok {
			t.Errorf("%s should have been evicted", k)
		}
	}
	if c.Len() != 3 {
		t.Errorf("Len = %d, want 3", c.Len())
	}
	if !c.Delete("d") || c.Delete("d") || c.Len() != 2 {
		t.Error("Delete should remove d exactly once")
	}
}

func TestLRUExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var evicted []string
		c := cache.NewLRU[string, int](10, time.Minute, func(k string, _ int) { evicted = append(evicted, k) })
		c.Set("a", 1)
		time.Sleep(30 * time.Second)
		c.Set("b", 2)
		if _, ok := c.Get("a"); !ok {
			t.Fatal("a expired early")
		}
		time.Sleep(30 * time.Second) // a is exactly 60s old: expired
		if _, ok := c.Get("a"); ok {
			t.Error("a should have expired after its TTL")
		}
		if _, ok := c.Get("b"); !ok {
			t.Error("b should still be live")
		}
		c.Set("b", 3) // resets b's TTL
		time.Sleep(45 * time.Second)
		if v, ok := c.Get("b"); !ok || v != 3 {
			t.Errorf("Set must reset the TTL: Get(b) = %v, %v", v, ok)
		}
		if !slices.Equal(evicted, []string{"a"}) {
			t.Errorf("evicted %v, want [a]", evicted)
		}
	})
}

// onEvict runs outside the lock, so it may call back into the cache.
func TestLRUEvictCallbackCanUseTheCache(t *testing.T) {
	var c *cache.LRU[int, int]
	done := make(chan struct{})
	c = cache.NewLRU[int, int](1, 0, func(int, int) {
		_ = c.Len() // deadlocks if Set still holds the mutex
		close(done)
	})
	c.Set(1, 1)
	// Run the evicting Set on another goroutine so a deadlock shows up as a
	// failure after 2s instead of hanging the whole test binary. (The stuck
	// goroutine is then leaked, which is fine: the test has already failed.)
	go c.Set(2, 2)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("onEvict deadlocked: it was called while holding the lock")
	}
}

func TestLRUConcurrentUse(t *testing.T) {
	c := cache.NewLRU[int, int](64, time.Minute, nil)
	var wg sync.WaitGroup
	for g := range 16 {
		wg.Go(func() {
			for i := range 1000 {
				k := (g*7 + i) % 100
				c.Set(k, i)
				c.Get(k)
				if i%10 == 0 {
					c.Delete(k)
				}
			}
		})
	}
	wg.Wait()
	if c.Len() > 64 {
		t.Errorf("Len = %d exceeds capacity", c.Len())
	}
}

func TestLoaderCachesAndShares(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var loads atomic.Int32
		l := cache.NewLoader[string](cache.NewLRU[string, string](10, time.Minute, nil),
			func(ctx context.Context, key string) (string, error) {
				loads.Add(1)
				time.Sleep(100 * time.Millisecond) // a slow database
				return "value-of-" + key, nil
			})

		// A stampede: 100 concurrent misses for the same key.
		var wg sync.WaitGroup
		for range 100 {
			wg.Go(func() {
				v, err := l.Get(t.Context(), "m42")
				if err != nil || v != "value-of-m42" {
					t.Errorf("Get = %q, %v", v, err)
				}
			})
		}
		wg.Wait()
		if n := loads.Load(); n != 1 {
			t.Errorf("%d loads for 100 concurrent misses, want 1 (singleflight)", n)
		}

		// Now it's cached.
		if _, err := l.Get(t.Context(), "m42"); err != nil || loads.Load() != 1 {
			t.Errorf("a cached key must not load again (loads = %d)", loads.Load())
		}
		// Expired: one new load.
		time.Sleep(time.Minute)
		if _, err := l.Get(t.Context(), "m42"); err != nil || loads.Load() != 2 {
			t.Errorf("after the TTL, want exactly one reload (loads = %d)", loads.Load())
		}
		l.Forget("m42")
		if _, err := l.Get(t.Context(), "m42"); err != nil || loads.Load() != 3 {
			t.Errorf("after Forget, want a reload (loads = %d)", loads.Load())
		}
	})
}

func TestLoaderErrorsAreNotCached(t *testing.T) {
	var calls atomic.Int32
	boom := errors.New("db down")
	l := cache.NewLoader[int](cache.NewLRU[string, int](10, 0, nil), func(context.Context, string) (int, error) {
		if calls.Add(1) == 1 {
			return 0, boom
		}
		return 7, nil
	})
	if _, err := l.Get(t.Context(), "k"); !errors.Is(err, boom) {
		t.Fatalf("error = %v, want %v", err, boom)
	}
	if v, err := l.Get(t.Context(), "k"); err != nil || v != 7 {
		t.Errorf("second Get = %v, %v; errors must not be cached", v, err)
	}
}

// One caller giving up must not fail the load the others are waiting for.
func TestLoaderCallerCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var loadSawCancel atomic.Bool
		l := cache.NewLoader[int](cache.NewLRU[string, int](10, 0, nil), func(ctx context.Context, _ string) (int, error) {
			select {
			case <-time.After(time.Second):
				return 42, nil
			case <-ctx.Done():
				loadSawCancel.Store(true)
				return 0, ctx.Err()
			}
		})
		impatient, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
		defer cancel()

		var wg sync.WaitGroup
		wg.Go(func() {
			if _, err := l.Get(impatient, "k"); !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("impatient caller: error = %v, want DeadlineExceeded", err)
			}
		})
		wg.Go(func() {
			if v, err := l.Get(t.Context(), "k"); err != nil || v != 42 {
				t.Errorf("patient caller: Get = %v, %v; want 42", v, err)
			}
		})
		wg.Wait()
		if loadSawCancel.Load() {
			t.Error("the shared load was cancelled by one caller's context")
		}
	})
}

func TestSharded(t *testing.T) {
	s := cache.NewSharded[int](5, 100, 0) // rounds up to 8 shards
	for i := range 500 {
		s.Set(strconv.Itoa(i), i)
	}
	if s.Len() > 8*100 {
		t.Errorf("Len = %d exceeds total capacity", s.Len())
	}
	for i := range 500 {
		if v, ok := s.Get(strconv.Itoa(i)); ok && v != i {
			t.Errorf("Get(%d) = %d", i, v)
		}
	}
	s.Set("x", 1)
	if !s.Delete("x") {
		t.Error("Delete(x) = false")
	}
	var _ cache.Cache[int] = s
	var _ cache.Cache[int] = cache.NewLRU[string, int](1, 0, nil)
}

// go test -run '^$' -bench Parallel -cpu 1,4,8 ./internal/cache
func BenchmarkGetParallel(b *testing.B) {
	keys := make([]string, 1024)
	for i := range keys {
		keys[i] = fmt.Sprintf("merchant-%d", i)
	}
	run := func(b *testing.B, c cache.Cache[int]) {
		for i, k := range keys {
			c.Set(k, i)
		}
		b.RunParallel(func(pb *testing.PB) {
			i := 0
			for pb.Next() {
				c.Get(keys[i&1023])
				i++
			}
		})
	}
	b.Run("single-lock", func(b *testing.B) { run(b, cache.NewLRU[string, int](2048, 0, nil)) })
	b.Run("sharded-32", func(b *testing.B) { run(b, cache.NewSharded[int](32, 64, 0)) })
}
