package acquirer

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"time"

	"example.com/payd/internal/breaker"
	"example.com/payd/internal/payment"
)

// Bank is one acquirer the Router can use.
type Bank struct {
	Name    string
	Client  payment.Acquirer
	Breaker *breaker.Breaker
}

// Router sends each call to a healthy bank and retries only when it's safe.
//
// The rules, which are the point of the package:
//
//   - Banks are tried in order; a bank whose breaker is open is skipped
//     without a call.
//   - ErrAcquirerUnavailable (the request never reached the bank): count a
//     failure and fail over to the next bank. Safe, because nothing happened.
//   - ErrOutcomeUnknown (a timeout after sending): count a failure and retry
//     the SAME bank with the SAME idempotency key, with backoff. Never fail
//     over: the first bank may have charged, and a second bank knows
//     nothing about the first bank's key.
//   - Any other error is a bad request: return it, no retry, no failure.
//   - Authorize is never hedged. Two concurrent attempts are two charges
//     unless both reach the same bank with the same key, and even then
//     you've doubled the bank's load for nothing.
type Router struct {
	Banks []*Bank

	AttemptTimeout time.Duration // per attempt; the caller's deadline still applies
	MaxAttempts    int           // per bank, for ErrOutcomeUnknown retries (>= 1)
	BaseBackoff    time.Duration
	MaxBackoff     time.Duration
}

var _ payment.Acquirer = (*Router)(nil)

func (r *Router) Authorize(ctx context.Context, req payment.AuthRequest) (payment.AuthResult, error) {
	var res payment.AuthResult
	err := r.route(ctx, req.Acquirer, func(ctx context.Context, b *Bank) error {
		payment.ReportAcquirer(ctx, req.PaymentID, b.Name)
		var err error
		res, err = b.Client.Authorize(ctx, req)
		return err
	})
	return res, err
}

// Capture, Void and Refund must go to the bank that authorized the payment.
func (r *Router) Capture(ctx context.Context, req payment.OpRequest) error {
	return r.route(ctx, req.Acquirer, func(ctx context.Context, b *Bank) error { return b.Client.Capture(ctx, req) })
}

func (r *Router) Void(ctx context.Context, req payment.OpRequest) error {
	return r.route(ctx, req.Acquirer, func(ctx context.Context, b *Bank) error { return b.Client.Void(ctx, req) })
}

func (r *Router) Refund(ctx context.Context, req payment.OpRequest) error {
	return r.route(ctx, req.Acquirer, func(ctx context.Context, b *Bank) error { return b.Client.Refund(ctx, req) })
}

// route tries banks in order (only pinned, if set) under the rules above.
func (r *Router) route(ctx context.Context, pinned string, call func(context.Context, *Bank) error) error {
	banks := r.Banks
	if pinned != "" {
		banks = nil
		for _, b := range r.Banks {
			if b.Name == pinned {
				banks = []*Bank{b}
			}
		}
		if banks == nil {
			return fmt.Errorf("acquirer: unknown bank %q", pinned)
		}
	}

	var errs []error
	for _, b := range banks {
		err := r.tryBank(ctx, b, call)
		switch {
		case err == nil:
			return nil
		case errors.Is(err, payment.ErrAcquirerUnavailable):
			errs = append(errs, err)
			continue // nothing happened at this bank: the next one is safe
		default:
			return err // success-or-unknown at this bank, or a bad request: stop here
		}
	}
	return fmt.Errorf("%w: every bank failed or is open: %w", payment.ErrAcquirerUnavailable, errors.Join(errs...))
}

func (r *Router) tryBank(ctx context.Context, b *Bank, call func(context.Context, *Bank) error) error {
	attempts := max(r.MaxAttempts, 1)
	var err error
	for attempt := range attempts {
		if attempt > 0 {
			if werr := sleep(ctx, Backoff(attempt-1, r.BaseBackoff, r.MaxBackoff, rand.Float64)); werr != nil {
				return fmt.Errorf("%w: %w (last error: %w)", ErrOutcomeUnknown, werr, err)
			}
		}
		if !b.Breaker.Allow() {
			if attempt == 0 {
				return fmt.Errorf("%s: %w: %w", b.Name, payment.ErrAcquirerUnavailable, breaker.ErrOpen)
			}
			return err // opened while we were retrying: the outcome is still unknown
		}
		err = r.attempt(ctx, b, call)
		switch {
		case err == nil:
			b.Breaker.Success()
			return nil
		case errors.Is(err, payment.ErrAcquirerUnavailable):
			b.Breaker.Failure()
			return err
		case errors.Is(err, ErrOutcomeUnknown):
			b.Breaker.Failure()
			if ctx.Err() != nil {
				return err // the caller gave up; don't retry past its deadline
			}
			continue // same bank, same key
		default:
			b.Breaker.Success() // the bank answered; the request was just bad
			return err
		}
	}
	return err
}

func (r *Router) attempt(ctx context.Context, b *Bank, call func(context.Context, *Bank) error) error {
	if r.AttemptTimeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, r.AttemptTimeout)
		defer cancel()
	}
	return call(ctx, b)
}

// Backoff returns the wait before retry number attempt (0-based) using
// exponential backoff with full jitter: a uniform random duration in
// [0, min(max, base*2^attempt)). Full jitter spreads retries from many
// clients apart instead of having them collide in waves.
func Backoff(attempt int, base, maxWait time.Duration, rnd func() float64) time.Duration {
	if base <= 0 {
		return 0
	}
	ceiling := maxWait
	if attempt < 62 && base<<attempt > 0 && base<<attempt < maxWait {
		ceiling = base << attempt
	}
	return time.Duration(rnd() * float64(ceiling))
}

func sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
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
