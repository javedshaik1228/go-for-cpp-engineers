package workpool_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"go.uber.org/goleak"

	"example.com/payd/internal/workpool"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

func TestRunsEveryJobWithBoundedWorkers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var inFlight, peak, done atomic.Int32
		p := workpool.New(4, 16, func(ctx context.Context, n int) {
			cur := inFlight.Add(1)
			defer inFlight.Add(-1)
			for old := peak.Load(); cur > old && !peak.CompareAndSwap(old, cur); old = peak.Load() {
			}
			time.Sleep(10 * time.Millisecond)
			done.Add(1)
		})
		for i := range 40 {
			if err := p.Submit(t.Context(), i); err != nil {
				t.Fatalf("Submit(%d): %v", i, err)
			}
		}
		if err := p.Close(t.Context()); err != nil {
			t.Fatalf("Close: %v", err)
		}
		if done.Load() != 40 || peak.Load() != 4 {
			t.Errorf("done %d jobs with peak concurrency %d; want 40 and 4", done.Load(), peak.Load())
		}
	})
}

// Backpressure: with every worker busy and the queue full, Submit blocks
// until its context ends.
func TestSubmitBlocksWhenFull(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		p := workpool.New(1, 1, func(ctx context.Context, _ int) { <-release })
		_ = p.Submit(t.Context(), 1) // the worker takes it
		synctest.Wait()
		_ = p.Submit(t.Context(), 2) // fills the queue

		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		start := time.Now()
		if err := p.Submit(ctx, 3); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("Submit on a full pool: error = %v, want DeadlineExceeded", err)
		}
		if time.Since(start) != time.Second {
			t.Errorf("Submit gave up after %v, want 1s", time.Since(start))
		}
		close(release)
		if err := p.Close(t.Context()); err != nil {
			t.Fatalf("Close: %v", err)
		}
	})
}

func TestSubmitAfterClose(t *testing.T) {
	p := workpool.New(2, 0, func(context.Context, int) {})
	if err := p.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := p.Submit(t.Context(), 1); !errors.Is(err, workpool.ErrClosed) {
		t.Errorf("error = %v, want ErrClosed", err)
	}
	if err := p.Close(t.Context()); err != nil {
		t.Errorf("second Close: %v", err)
	}
}

// Close unblocks a Submit that's waiting for room.
func TestCloseReleasesBlockedSubmit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		p := workpool.New(1, 0, func(ctx context.Context, _ int) { <-release })
		_ = p.Submit(t.Context(), 1)
		synctest.Wait()

		errc := make(chan error, 1)
		go func() { errc <- p.Submit(t.Context(), 2) }()
		synctest.Wait() // the second Submit is now blocked

		closed := make(chan error, 1)
		go func() { closed <- p.Close(t.Context()) }()
		if err := <-errc; !errors.Is(err, workpool.ErrClosed) {
			t.Errorf("blocked Submit: error = %v, want ErrClosed", err)
		}
		close(release)
		if err := <-closed; err != nil {
			t.Errorf("Close: %v", err)
		}
	})
}

// A drain that runs out of time cancels running jobs and drops queued ones.
func TestCloseDeadlineCancelsRunningJobs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var cancelled, started atomic.Int32
		p := workpool.New(2, 10, func(ctx context.Context, _ int) {
			started.Add(1)
			select {
			case <-time.After(time.Hour):
			case <-ctx.Done():
				cancelled.Add(1)
			}
		})
		for i := range 6 {
			_ = p.Submit(t.Context(), i)
		}
		synctest.Wait()

		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		start := time.Now()
		if err := p.Close(ctx); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Close: error = %v, want DeadlineExceeded", err)
		}
		if time.Since(start) != 5*time.Second {
			t.Errorf("Close returned after %v, want the 5s drain deadline", time.Since(start))
		}
		if started.Load() != 2 || cancelled.Load() != 2 {
			t.Errorf("started %d, cancelled %d; want the 2 running jobs cancelled and the 4 queued ones dropped",
				started.Load(), cancelled.Load())
		}
	})
}

// Hammer Submit and Close concurrently: -race must stay quiet and nothing
// may panic with "send on closed channel".
func TestConcurrentSubmitAndClose(t *testing.T) {
	for range 50 {
		p := workpool.New(3, 2, func(context.Context, int) {})
		var wg sync.WaitGroup
		for i := range 20 {
			wg.Go(func() {
				err := p.Submit(context.Background(), i)
				if err != nil && !errors.Is(err, workpool.ErrClosed) {
					t.Errorf("Submit: %v", err)
				}
			})
		}
		wg.Go(func() {
			if err := p.Close(context.Background()); err != nil {
				t.Errorf("Close: %v", err)
			}
		})
		wg.Wait()
	}
}
