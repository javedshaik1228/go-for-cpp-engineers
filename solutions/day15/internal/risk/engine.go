package risk

import (
	"context"
	"errors"
	"fmt"
	"sync"
)

// Decision is the combined verdict. Score is the highest signal score, and
// Signals are in the same order as Engine.Checkers.
type Decision struct {
	Allow   bool
	Score   int
	Signals []Signal
}

// Engine runs every checker concurrently and declines when any signal
// scores DeclineAt or more.
//
// This is version 1: it waits for every checker, however slow, and fails
// if any checker fails. Day 6 adds deadlines, bounded concurrency, a policy
// for missing signals, and hedging.
type Engine struct {
	Checkers  []Checker
	DeclineAt int
}

// result carries one checker's answer back to Evaluate, tagged with its
// index so the signals can be put back in checker order.
type result struct {
	i   int
	sig Signal
	err error
}

// Evaluate asks every checker in parallel and combines the answers.
func (e *Engine) Evaluate(ctx context.Context, req Request) (Decision, error) {
	// Buffered to len(Checkers): every goroutine can deliver its result and
	// exit even if Evaluate stopped reading. Unbuffered, an early return
	// below would strand the remaining senders forever (a goroutine leak).
	results := make(chan result, len(e.Checkers))
	var wg sync.WaitGroup
	for i, c := range e.Checkers {
		wg.Go(func() { // i and c are per-iteration variables since Go 1.22
			sig, err := c.Check(ctx, req)
			if err == nil && sig.Checker == "" {
				sig.Checker = c.Name()
			}
			results <- result{i: i, sig: sig, err: err}
		})
	}
	// Close results once every sender is done, so the range below ends.
	go func() {
		wg.Wait()
		close(results)
	}()

	d := Decision{Signals: make([]Signal, len(e.Checkers))}
	var errs []error
	for r := range results {
		if r.err != nil {
			errs = append(errs, fmt.Errorf("risk: %s: %w", e.Checkers[r.i].Name(), r.err))
			continue
		}
		d.Signals[r.i] = r.sig
		d.Score = max(d.Score, r.sig.Score)
	}
	if len(errs) > 0 {
		return Decision{}, errors.Join(errs...)
	}
	d.Allow = d.Score < e.DeclineAt
	return d, nil
}
