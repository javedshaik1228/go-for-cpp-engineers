// Package sim holds the simulated outside world: a bank (acquirer) and
// risk checkers. Day 8 runs them in-process; Day 9 serves the same logic
// over gRPC from cmd/sim.
package sim

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"sync"
	"time"

	"example.com/payd/internal/payment"
)

// Test card tokens the simulators understand.
const (
	TokenOK      = "tok_ok"      // approved, low risk
	TokenDecline = "tok_decline" // the bank declines
	TokenRisky   = "tok_risky"   // risk scores it 95
)

// ErrUnavailable is what a simulated outage returns. It wraps
// payment.ErrAcquirerUnavailable: the request never reached the bank.
var ErrUnavailable = fmt.Errorf("sim: acquirer unavailable: %w", payment.ErrAcquirerUnavailable)

// Acquirer simulates a bank. Every operation is idempotent per key: a retry
// with the same key returns the first answer and charges nothing extra,
// which is exactly the contract payd relies on.
type Acquirer struct {
	Name string

	mu          sync.Mutex
	latency     time.Duration
	failureRate float64
	auths       map[string]payment.AuthResult // by idempotency key
	ops         map[string]struct{}           // captures, voids, refunds by key
	charges     int                           // distinct approved authorizations
	calls       int
	slowN       int           // the next slowN calls respond late...
	slowFor     time.Duration // ...by this much, after doing the work
}

// NewAcquirer returns a bank that approves everything except TokenDecline.
func NewAcquirer(name string) *Acquirer {
	return &Acquirer{Name: name, auths: make(map[string]payment.AuthResult), ops: make(map[string]struct{})}
}

// SetLatency makes every call take d.
func (a *Acquirer) SetLatency(d time.Duration) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.latency = d
}

// SetFailureRate makes a fraction (0..1) of calls fail with ErrUnavailable
// before doing anything.
func (a *Acquirer) SetFailureRate(r float64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.failureRate = r
}

// SlowResponses makes the next n calls do their work and then take d to
// respond. A client with a shorter deadline sees DeadlineExceeded even
// though the bank charged: the ambiguous case keyed retries exist for.
func (a *Acquirer) SlowResponses(n int, d time.Duration) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.slowN, a.slowFor = n, d
}

// respondLate waits out a pending slow response, if any.
func (a *Acquirer) respondLate(ctx context.Context) error {
	a.mu.Lock()
	var d time.Duration
	if a.slowN > 0 {
		a.slowN--
		d = a.slowFor
	}
	a.mu.Unlock()
	if d == 0 {
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// Charges returns how many distinct authorizations were approved.
func (a *Acquirer) Charges() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.charges
}

// Calls returns how many calls arrived, including failed and repeated ones.
func (a *Acquirer) Calls() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.calls
}

func (a *Acquirer) begin(ctx context.Context) error {
	a.mu.Lock()
	a.calls++
	latency, fail := a.latency, a.failureRate > 0 && rand.Float64() < a.failureRate
	a.mu.Unlock()
	if latency > 0 {
		t := time.NewTimer(latency)
		defer t.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
		}
	}
	if fail {
		return ErrUnavailable
	}
	return nil
}

func (a *Acquirer) Authorize(ctx context.Context, r payment.AuthRequest) (payment.AuthResult, error) {
	if r.IdempotencyKey == "" {
		return payment.AuthResult{}, errors.New("sim: idempotency key required")
	}
	if err := a.begin(ctx); err != nil {
		return payment.AuthResult{}, err
	}
	res := a.authorize(r)
	if err := a.respondLate(ctx); err != nil {
		return payment.AuthResult{}, err // charged, but the caller won't hear about it
	}
	return res, nil
}

func (a *Acquirer) authorize(r payment.AuthRequest) payment.AuthResult {
	a.mu.Lock()
	defer a.mu.Unlock()
	if res, ok := a.auths[r.IdempotencyKey]; ok {
		return res // a retry: same answer, no new charge
	}
	res := payment.AuthResult{Approved: r.Source != TokenDecline, Acquirer: a.Name}
	if res.Approved {
		a.charges++
		res.Reference = fmt.Sprintf("%s-auth-%d", a.Name, a.charges)
	} else {
		res.DeclineCode = "do_not_honor"
	}
	a.auths[r.IdempotencyKey] = res
	return res
}

func (a *Acquirer) op(ctx context.Context, r payment.OpRequest) error {
	if r.IdempotencyKey == "" {
		return errors.New("sim: idempotency key required")
	}
	if err := a.begin(ctx); err != nil {
		return err
	}
	a.mu.Lock()
	a.ops[r.IdempotencyKey] = struct{}{}
	a.mu.Unlock()
	return a.respondLate(ctx)
}

func (a *Acquirer) Capture(ctx context.Context, r payment.OpRequest) error { return a.op(ctx, r) }
func (a *Acquirer) Void(ctx context.Context, r payment.OpRequest) error    { return a.op(ctx, r) }
func (a *Acquirer) Refund(ctx context.Context, r payment.OpRequest) error  { return a.op(ctx, r) }
