package ratelimit_test

import (
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"example.com/payd/internal/ratelimit"
)

func TestBurstThenRefill(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := ratelimit.New(2, 5) // 2 per second, burst 5
		for i := range 5 {
			if ok, _ := l.Allow("m42"); !ok {
				t.Fatalf("request %d of the burst was refused", i+1)
			}
		}
		ok, retry := l.Allow("m42")
		if ok {
			t.Fatal("the 6th request in the same instant must be refused")
		}
		if retry != 500*time.Millisecond {
			t.Errorf("Retry-After = %v, want 500ms (one token at 2/s)", retry)
		}

		time.Sleep(retry)
		if ok, _ := l.Allow("m42"); !ok {
			t.Error("a token should be available after Retry-After")
		}
		if ok, _ := l.Allow("m42"); ok {
			t.Error("only one token should have refilled")
		}

		time.Sleep(time.Hour) // refill is capped at burst
		allowed := 0
		for range 10 {
			if ok, _ := l.Allow("m42"); ok {
				allowed++
			}
		}
		if allowed != 5 {
			t.Errorf("after a long idle period %d requests passed, want burst = 5", allowed)
		}
	})
}

func TestKeysAreIndependent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := ratelimit.New(1, 1)
		if ok, _ := l.Allow("a"); !ok {
			t.Fatal("a refused")
		}
		if ok, _ := l.Allow("a"); ok {
			t.Fatal("a should be limited")
		}
		if ok, _ := l.Allow("b"); !ok {
			t.Error("b must not be affected by a's traffic")
		}
	})
}

func TestSustainedRate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := ratelimit.New(10, 1)
		allowed := 0
		for range 1000 { // one attempt every 10ms for 10s
			if ok, _ := l.Allow("m"); ok {
				allowed++
			}
			time.Sleep(10 * time.Millisecond)
		}
		if allowed < 99 || allowed > 101 {
			t.Errorf("%d requests allowed in 10s at 10/s", allowed)
		}
	})
}

func TestConcurrentCallersNeverExceedTheBucket(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := ratelimit.New(1, 50)
		var ok atomic.Int32
		var wg sync.WaitGroup
		for range 200 {
			wg.Go(func() {
				if allowed, _ := l.Allow("m"); allowed {
					ok.Add(1)
				}
			})
		}
		wg.Wait()
		if ok.Load() != 50 {
			t.Errorf("%d of 200 concurrent requests allowed, want exactly burst = 50", ok.Load())
		}
	})
}
