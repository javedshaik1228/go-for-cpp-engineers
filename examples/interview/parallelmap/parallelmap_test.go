package parallelmap_test

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"example.com/examples/interview/parallelmap"
)

func TestMapKeepsInputOrder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		items := []int{5, 1, 4, 2, 3}
		got, err := parallelmap.Map(t.Context(), items, 3, func(_ context.Context, n int) (int, error) {
			time.Sleep(time.Duration(n) * time.Millisecond) // finish out of order
			return n * n, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if want := []int{25, 1, 16, 4, 9}; !slices.Equal(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	})
}

func TestMapRespectsTheLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var now, most atomic.Int32
		_, err := parallelmap.Map(t.Context(), make([]int, 50), 4, func(context.Context, int) (int, error) {
			n := now.Add(1)
			for m := most.Load(); n > m && !most.CompareAndSwap(m, n); m = most.Load() {
			}
			time.Sleep(10 * time.Millisecond)
			now.Add(-1)
			return 0, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if most.Load() != 4 {
			t.Fatalf("at most %d calls ran at once, want exactly 4", most.Load())
		}
	})
}

func TestMapStopsOnTheFirstError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		boom := errors.New("boom")
		var started, cancelled atomic.Int32
		start := time.Now()
		_, err := parallelmap.Map(t.Context(), make([]int, 100), 5, func(ctx context.Context, _ int) (int, error) {
			n := started.Add(1)
			if n == 3 {
				time.Sleep(5 * time.Millisecond)
				return 0, boom
			}
			select {
			case <-ctx.Done():
				cancelled.Add(1)
				return 0, ctx.Err()
			case <-time.After(time.Second):
				return 0, nil
			}
		})
		if !errors.Is(err, boom) {
			t.Fatalf("err = %v, want the first error, boom", err)
		}
		if took := time.Since(start); took > 100*time.Millisecond {
			t.Fatalf("Map took %v: the others should have been cancelled at once", took)
		}
		if started.Load() > 10 {
			t.Fatalf("%d calls started after the failure; new calls should stop", started.Load())
		}
		if cancelled.Load() == 0 {
			t.Fatal("running calls should see their context cancelled")
		}
	})
}

func TestMapHonoursTheCallersContext(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 25*time.Millisecond)
		defer cancel()
		_, err := parallelmap.Map(ctx, make([]int, 100), 2, func(ctx context.Context, _ int) (int, error) {
			select {
			case <-ctx.Done():
				return 0, ctx.Err()
			case <-time.After(10 * time.Millisecond):
				return 0, nil
			}
		})
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("err = %v, want DeadlineExceeded", err)
		}
	})
}

func TestMapEmptyAndZeroLimit(t *testing.T) {
	got, err := parallelmap.Map(t.Context(), []string{}, 0, func(context.Context, string) (int, error) { return 1, nil })
	if err != nil || len(got) != 0 {
		t.Fatalf("empty input: %v, %v", got, err)
	}
	got, err = parallelmap.Map(t.Context(), []string{"a", "bb"}, 0, func(_ context.Context, s string) (int, error) { return len(s), nil })
	if err != nil || !slices.Equal(got, []int{1, 2}) {
		t.Fatalf("limit 0 should mean 1: %v, %v", got, err)
	}
}
