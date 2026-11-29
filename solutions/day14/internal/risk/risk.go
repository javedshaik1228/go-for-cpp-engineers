// Package risk scores payments for fraud by asking several independent
// checkers in parallel and combining their signals into a decision.
package risk

import (
	"context"
	"time"

	"example.com/payd/internal/money"
)

// Request is what a checker sees about a payment.
type Request struct {
	PaymentID  string
	MerchantID string
	Amount     money.Amount
	Source     string // opaque card token; payd never sees card numbers
}

// Signal is one checker's opinion: Score runs from 0 (looks fine) to 100
// (certainly fraud).
type Signal struct {
	Checker string
	Score   int
	Reason  string
}

// Checker is one risk check: a rules engine, a velocity counter, a vendor.
// Check must return promptly when ctx is cancelled.
type Checker interface {
	Name() string
	Check(ctx context.Context, req Request) (Signal, error)
}

// Func adapts a function to a Checker, like http.HandlerFunc.
func Func(name string, fn func(context.Context, Request) (Signal, error)) Checker {
	return funcChecker{name: name, fn: fn}
}

type funcChecker struct {
	name string
	fn   func(context.Context, Request) (Signal, error)
}

func (f funcChecker) Name() string { return f.name }

func (f funcChecker) Check(ctx context.Context, req Request) (Signal, error) {
	return f.fn(ctx, req)
}

// Static is a Checker for tests and local runs: after Delay it returns
// Score, or Err if set. It stops waiting when ctx is cancelled.
type Static struct {
	ID    string
	Score int
	Delay time.Duration
	Err   error
}

func (s Static) Name() string { return s.ID }

func (s Static) Check(ctx context.Context, _ Request) (Signal, error) {
	if s.Delay > 0 {
		timer := time.NewTimer(s.Delay)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return Signal{}, ctx.Err()
		case <-timer.C:
		}
	}
	if s.Err != nil {
		return Signal{}, s.Err
	}
	return Signal{Checker: s.ID, Score: s.Score}, nil
}
