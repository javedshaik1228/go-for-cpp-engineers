package breaker_test

import (
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"example.com/payd/internal/breaker"
)

func TestOpensAfterThresholdConsecutiveFailures(t *testing.T) {
	b := breaker.New(3, time.Minute, nil)
	for range 2 {
		b.Failure()
	}
	b.Success() // a success resets the streak
	for range 2 {
		b.Failure()
	}
	if b.State() != breaker.Closed {
		t.Fatalf("state = %v after 2 consecutive failures, want closed", b.State())
	}
	b.Failure()
	if b.State() != breaker.Open || b.Allow() {
		t.Errorf("after 3 consecutive failures: state %v, Allow %v; want open, false", b.State(), b.Allow())
	}
}

func TestHalfOpenProbe(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var changes []string
		b := breaker.New(1, 10*time.Second, func(from, to breaker.State) {
			changes = append(changes, from.String()+"->"+to.String())
		})
		b.Failure()
		time.Sleep(9 * time.Second)
		if b.Allow() {
			t.Fatal("allowed a call during the cooldown")
		}
		time.Sleep(time.Second)

		if !b.Allow() {
			t.Fatal("the first call after the cooldown should be the probe")
		}
		if b.State() != breaker.HalfOpen || b.Allow() {
			t.Fatal("only one probe may be in flight")
		}
		b.Failure() // the probe failed: open again, new cooldown
		if b.State() != breaker.Open || b.Allow() {
			t.Fatalf("after a failed probe: %v", b.State())
		}
		time.Sleep(10 * time.Second)
		if !b.Allow() {
			t.Fatal("second probe refused")
		}
		b.Success()
		if b.State() != breaker.Closed || !b.Allow() {
			t.Fatalf("after a successful probe: %v", b.State())
		}
		want := []string{"closed->open", "open->half-open", "half-open->open", "open->half-open", "half-open->closed"}
		if !slices.Equal(changes, want) {
			t.Errorf("transitions = %v\nwant          %v", changes, want)
		}
	})
}

func TestDo(t *testing.T) {
	b := breaker.New(2, time.Minute, nil)
	boom, badInput := errors.New("connection refused"), errors.New("invalid argument")
	isFailure := func(err error) bool { return !errors.Is(err, badInput) }

	for range 5 {
		_ = b.Do(func() error { return badInput }, isFailure)
	}
	if b.State() != breaker.Closed {
		t.Fatal("caller errors must not open the breaker")
	}
	_ = b.Do(func() error { return boom }, isFailure)
	_ = b.Do(func() error { return boom }, isFailure)
	called := false
	err := b.Do(func() error { called = true; return nil }, isFailure)
	if !errors.Is(err, breaker.ErrOpen) || called {
		t.Errorf("open breaker: err %v, called %v; want ErrOpen without calling", err, called)
	}
}

// Many goroutines failing at once: exactly one opens the breaker, and after
// the cooldown exactly one gets the probe.
func TestConcurrentTransitionsHaveOneWinner(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var opened atomic.Int32
		b := breaker.New(5, time.Second, func(_, to breaker.State) {
			if to == breaker.Open {
				opened.Add(1)
			}
		})
		var wg sync.WaitGroup
		for range 50 {
			wg.Go(b.Failure)
		}
		wg.Wait()
		if opened.Load() != 1 {
			t.Errorf("opened %d times, want 1", opened.Load())
		}

		time.Sleep(time.Second)
		var probes atomic.Int32
		for range 50 {
			wg.Go(func() {
				if b.Allow() {
					probes.Add(1)
				}
			})
		}
		wg.Wait()
		if probes.Load() != 1 {
			t.Errorf("%d probes allowed in half-open, want 1", probes.Load())
		}
	})
}
