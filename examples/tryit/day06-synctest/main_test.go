package main

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

// fetch waits for a reply or gives up after timeout.
func fetch(ctx context.Context, reply <-chan string, timeout time.Duration) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	select {
	case r := <-reply:
		return r, nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// Inside a synctest bubble the clock is fake: it jumps ahead whenever every
// goroutine in the bubble is blocked. A 30-second timeout takes no time.
func TestFetchTimesOut(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		_, err := fetch(t.Context(), make(chan string), 30*time.Second)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("err = %v, want DeadlineExceeded", err)
		}
		t.Logf("fake time elapsed: %v", time.Since(start))
	})
}

func TestFetchReplies(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reply := make(chan string, 1)
		go func() {
			time.Sleep(5 * time.Second)
			reply <- "ok"
		}()
		got, err := fetch(t.Context(), reply, 30*time.Second)
		if err != nil || got != "ok" {
			t.Fatalf("got %q, %v", got, err)
		}
		synctest.Wait() // every goroutine in the bubble has finished or is blocked
	})
}
