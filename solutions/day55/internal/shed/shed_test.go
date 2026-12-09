package shed_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"example.com/payd/internal/shed"
)

func TestShedAdmitsUpToTheLimit(t *testing.T) {
	l := shed.New(2, 0, time.Second)
	r1, err1 := l.Acquire(t.Context())
	r2, err2 := l.Acquire(t.Context())
	if err1 != nil || err2 != nil {
		t.Fatalf("the first two must get slots: %v, %v", err1, err2)
	}
	if l.InFlight() != 2 {
		t.Fatalf("InFlight = %d, want 2", l.InFlight())
	}
	if _, err := l.Acquire(t.Context()); !errors.Is(err, shed.ErrOverloaded) {
		t.Fatalf("third with no queue: err = %v, want ErrOverloaded", err)
	}
	r1()
	r3, err := l.Acquire(t.Context())
	if err != nil {
		t.Fatalf("a released slot is reusable: %v", err)
	}
	r2()
	r3()
	if l.InFlight() != 0 || l.Shed() != 1 {
		t.Fatalf("InFlight = %d, Shed = %d; want 0 and 1", l.InFlight(), l.Shed())
	}
}

func TestShedQueueWaitsThenTimesOut(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := shed.New(1, 1, 100*time.Millisecond)
		release, _ := l.Acquire(t.Context())

		var wg sync.WaitGroup
		var err error
		start := time.Now()
		wg.Go(func() { _, err = l.Acquire(t.Context()) })
		synctest.Wait()
		if l.Waiting() != 1 {
			t.Fatalf("Waiting = %d, want 1", l.Waiting())
		}
		if _, err := l.Acquire(t.Context()); !errors.Is(err, shed.ErrOverloaded) {
			t.Fatalf("with the queue full: err = %v, want ErrOverloaded", err)
		}
		wg.Wait()
		if !errors.Is(err, shed.ErrQueueTimeout) || time.Since(start) != 100*time.Millisecond {
			t.Fatalf("queued request: err = %v after %v; want ErrQueueTimeout after 100ms", err, time.Since(start))
		}
		release()
	})
}

func TestShedQueuedRequestGetsAFreedSlot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := shed.New(1, 5, time.Second)
		release, _ := l.Acquire(t.Context())
		var wg sync.WaitGroup
		var err error
		wg.Go(func() {
			var r func()
			r, err = l.Acquire(t.Context())
			if err == nil {
				r()
			}
		})
		time.Sleep(10 * time.Millisecond)
		release()
		wg.Wait()
		if err != nil {
			t.Fatalf("the waiting request should get the freed slot: %v", err)
		}
	})
}

func TestShedQueuedRequestLeavesWhenItsCallerDoes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := shed.New(1, 5, time.Minute)
		release, _ := l.Acquire(t.Context())
		defer release()
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
		defer cancel()
		if _, err := l.Acquire(ctx); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("err = %v, want DeadlineExceeded", err)
		}
		if l.Waiting() != 0 {
			t.Fatal("a request that gave up must leave the queue")
		}
	})
}

func TestCheckRefusesWhenTheDeadlineIsTooClose(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		if err := shed.Check(t.Context(), time.Hour); err != nil {
			t.Fatalf("no deadline means no limit: %v", err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 40*time.Millisecond)
		defer cancel()
		if err := shed.Check(ctx, 30*time.Millisecond); err != nil {
			t.Fatalf("40ms left, 30ms needed: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
		if err := shed.Check(ctx, 30*time.Millisecond); !errors.Is(err, shed.ErrNoBudget) {
			t.Fatalf("20ms left, 30ms needed: err = %v, want ErrNoBudget", err)
		}
	})
}

func TestShareGivesAFractionOfWhatsLeft(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		time.Sleep(200 * time.Millisecond) // 800ms left
		child, cancelChild := shed.Share(ctx, 0.5)
		defer cancelChild()
		dl, _ := child.Deadline()
		if left := time.Until(dl); left != 400*time.Millisecond {
			t.Fatalf("child has %v, want half of the 800ms left", left)
		}
		plain, cancelPlain := shed.Share(t.Context(), 0.5)
		defer cancelPlain()
		if _, ok := plain.Deadline(); ok {
			t.Fatal("no deadline in, no deadline out")
		}
	})
}
