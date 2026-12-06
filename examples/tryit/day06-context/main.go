package main

import (
	"context"
	"errors"
	"fmt"
	"time"
)

var ErrShutdown = errors.New("shutting down")

// slowCall stands in for any blocking step: it gives up when ctx does.
func slowCall(ctx context.Context, name string, d time.Duration) error {
	select {
	case <-time.After(d):
		fmt.Println(name, "finished")
		return nil
	case <-ctx.Done():
		return fmt.Errorf("%s: %w", name, context.Cause(ctx))
	}
}

func main() {
	root, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)

	// A child can only shorten its parent's deadline, never extend it.
	child, stop := context.WithTimeout(root, 50*time.Millisecond)
	defer stop()

	fmt.Println(slowCall(child, "fast", 10*time.Millisecond))
	fmt.Println(slowCall(child, "slow", time.Second)) // the child times out

	// Cancelling the root cancels every descendant, with a cause.
	other, stop2 := context.WithTimeout(root, time.Hour)
	defer stop2()
	cancel(ErrShutdown)
	err := slowCall(other, "other", time.Second)
	fmt.Println(err, "| is ErrShutdown:", errors.Is(err, ErrShutdown))
}
