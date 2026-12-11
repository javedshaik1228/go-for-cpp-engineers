package ttlcache_test

import (
	"fmt"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"example.com/examples/interview/ttlcache"
)

func TestCacheGetSetAndExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := ttlcache.New[string, int](time.Second, time.Minute)
		defer c.Close()
		c.Set("a", 1)
		if v, ok := c.Get("a"); !ok || v != 1 {
			t.Fatalf("Get(a) = %v, %v", v, ok)
		}
		time.Sleep(999 * time.Millisecond)
		if _, ok := c.Get("a"); !ok {
			t.Fatal("still valid just before the TTL")
		}
		time.Sleep(time.Millisecond)
		if _, ok := c.Get("a"); ok {
			t.Fatal("expired entries must be invisible at once, before the janitor runs")
		}
		if c.Len() != 1 {
			t.Fatal("the janitor hasn't run yet, so the entry is still stored")
		}
	})
}

func TestCacheSetRefreshesTheTTL(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := ttlcache.New[string, string](time.Second, time.Minute)
		defer c.Close()
		c.Set("k", "old")
		time.Sleep(800 * time.Millisecond)
		c.Set("k", "new")
		time.Sleep(800 * time.Millisecond)
		if v, ok := c.Get("k"); !ok || v != "new" {
			t.Fatalf("Get = %q, %v; the second Set restarts the TTL", v, ok)
		}
	})
}

func TestCacheJanitorRemovesExpiredEntries(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := ttlcache.New[int, int](time.Second, 100*time.Millisecond)
		defer c.Close()
		for i := range 100 {
			c.Set(i, i)
		}
		time.Sleep(500 * time.Millisecond)
		c.Set(1000, 1) // a fresh one
		time.Sleep(600 * time.Millisecond)
		synctest.Wait()
		if c.Len() != 1 {
			t.Fatalf("Len = %d after a sweep, want only the fresh entry", c.Len())
		}
	})
}

func TestCacheCloseStopsTheJanitor(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := ttlcache.New[int, int](time.Second, 10*time.Millisecond)
		c.Close()
		c.Close() // twice is fine
		// synctest.Test fails if the janitor goroutine is still running
		// when this function returns.
	})
}

func TestCacheIsSafeForConcurrentUse(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := ttlcache.New[string, int](50*time.Millisecond, 5*time.Millisecond)
		defer c.Close()
		var wg sync.WaitGroup
		for w := range 8 {
			wg.Go(func() {
				for i := range 200 {
					k := fmt.Sprint(i % 20)
					switch (i + w) % 3 {
					case 0:
						c.Set(k, i)
					case 1:
						c.Get(k)
					default:
						c.Delete(k)
					}
					if i%50 == 0 {
						time.Sleep(time.Millisecond)
					}
				}
			})
		}
		wg.Wait()
	})
}
