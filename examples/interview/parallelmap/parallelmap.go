// Package parallelmap is a live-coding classic: apply a function to every
// item with bounded concurrency, keep the input order, and stop early on
// the first error.
package parallelmap

import (
	"context"
	"sync"
)

// Map calls fn on every item, with at most limit calls running at once
// (limit < 1 means 1), and returns the results in input order.
//
// The first error cancels the context the other calls get, stops new calls
// from starting, and is returned. Map always waits for the calls already
// running, so no goroutine outlives it.
func Map[T, R any](ctx context.Context, items []T, limit int, fn func(context.Context, T) (R, error)) ([]R, error) {
	limit = max(limit, 1)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	out := make([]R, len(items)) // each goroutine writes only its own index
	sem := make(chan struct{}, limit)
	var (
		wg       sync.WaitGroup
		once     sync.Once
		firstErr error
	)
	fail := func(err error) {
		once.Do(func() {
			firstErr = err
			cancel()
		})
	}

	for i, item := range items {
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			fail(ctx.Err()) // the caller cancelled, or an earlier call failed
		}
		if ctx.Err() != nil {
			break
		}
		wg.Go(func() {
			defer func() { <-sem }()
			r, err := fn(ctx, item)
			if err != nil {
				fail(err)
				return
			}
			out[i] = r
		})
	}
	wg.Wait()
	if firstErr != nil {
		return nil, firstErr
	}
	return out, nil
}
