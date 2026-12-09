package risk

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"golang.org/x/sync/errgroup"
)

// Decision is the combined verdict. Score is the highest score among the
// signals that arrived. Signals are in Engine.Checkers order; a checker
// that failed or missed the deadline has a zero Signal there and its name
// in Missing.
type Decision struct {
	Allow   bool
	Score   int
	Signals []Signal
	Missing []string
	Reason  string
}

// Engine runs the checkers concurrently and combines their signals.
type Engine struct {
	Checkers []Checker

	// DeclineAt declines when any signal scores this much or more.
	DeclineAt int

	// Timeout bounds one evaluation. Checks still running when it fires
	// count as missing. Zero means no deadline beyond the caller's.
	Timeout time.Duration

	// MaxInFlight caps how many checks run at once. Zero means no cap.
	MaxInFlight int

	// FailClosedAt is the policy for missing signals: if any signal is
	// missing and the amount (in minor units) is at least FailClosedAt, the
	// payment is declined. Below it, the engine decides on the signals it
	// has (fail open). Zero means always fail closed.
	FailClosedAt int64
}

type result struct {
	i   int
	sig Signal
	err error
}

// Evaluate asks every checker and combines the answers. It returns an
// error only when the caller's ctx ends first; slow or failing checkers
// become missing signals and the policy decides.
func (e *Engine) Evaluate(parent context.Context, req Request) (Decision, error) {
	ctx, cancel := context.WithCancel(parent)
	if e.Timeout > 0 {
		ctx, cancel = context.WithTimeout(parent, e.Timeout)
	}
	// Returning cancels every check still running. Because results is
	// buffered, those goroutines can still deliver and exit: no leak.
	defer cancel()

	n := len(e.Checkers)
	results := make(chan result, n)

	var g errgroup.Group
	if e.MaxInFlight > 0 {
		g.SetLimit(e.MaxInFlight) // g.Go blocks while MaxInFlight checks run
	}
	// Launch from a separate goroutine: with a limit, g.Go blocks, and the
	// collection loop below must be free to stop at the deadline.
	go func() {
		for i, c := range e.Checkers {
			if ctx.Err() != nil {
				return // past the deadline: the rest count as missing
			}
			g.Go(func() error {
				sig, err := c.Check(ctx, req)
				if err == nil && sig.Checker == "" {
					sig.Checker = c.Name()
				}
				results <- result{i: i, sig: sig, err: err}
				return nil // errors become missing signals, not group failures
			})
		}
	}()

	got := make([]bool, n)
	d := Decision{Signals: make([]Signal, n)}
collect:
	for received := 0; received < n; received++ {
		select {
		case r := <-results:
			if r.err != nil {
				continue
			}
			got[r.i] = true
			d.Signals[r.i] = r.sig
			d.Score = max(d.Score, r.sig.Score)
		case <-ctx.Done():
			break collect
		}
	}
	if err := parent.Err(); err != nil {
		return Decision{}, fmt.Errorf("risk: evaluate: %w", err)
	}

	for i, ok := range got {
		if !ok {
			d.Missing = append(d.Missing, e.Checkers[i].Name())
		}
	}
	switch {
	case len(d.Missing) > 0 && req.Amount.Minor() >= e.FailClosedAt:
		d.Allow = false
		d.Reason = "missing signals: " + strings.Join(d.Missing, ", ")
	case d.Score >= e.DeclineAt:
		d.Allow = false
		d.Reason = fmt.Sprintf("score %d >= %d", d.Score, e.DeclineAt)
	default:
		d.Allow = true
	}
	return d, nil
}

// Hedged returns a Checker that asks replicas[0] and, if no answer arrives
// within after, also asks replicas[1], and so on. The first successful
// answer wins and the others are cancelled. A replica that fails starts
// the next one immediately.
//
// Hedging is only safe for idempotent reads like risk checks. Never hedge
// a call that moves money: two "winners" would mean two charges.
func Hedged(name string, after time.Duration, replicas ...Checker) Checker {
	return hedged{name: name, after: after, replicas: slices.Clone(replicas)}
}

type hedged struct {
	name     string
	after    time.Duration
	replicas []Checker
}

func (h hedged) Name() string { return h.name }

type answer struct {
	sig Signal
	err error
}

func (h hedged) Check(ctx context.Context, req Request) (Signal, error) {
	if len(h.replicas) == 0 {
		return Signal{}, fmt.Errorf("risk: %s: no replicas", h.name)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel() // the losers stop as soon as we return

	answers := make(chan answer, len(h.replicas)) // buffered: losers can always exit
	next, pending := 0, 0
	start := func() {
		c := h.replicas[next]
		next++
		pending++
		go func() {
			sig, err := c.Check(ctx, req)
			answers <- answer{sig: sig, err: err}
		}()
	}

	start()
	timer := time.NewTimer(h.after)
	defer timer.Stop()

	var errs []error
	for {
		select {
		case a := <-answers:
			pending--
			if a.err == nil {
				a.sig.Checker = h.name
				return a.sig, nil
			}
			errs = append(errs, a.err)
			switch {
			case next < len(h.replicas):
				start()
				timer.Reset(h.after)
			case pending == 0:
				return Signal{}, fmt.Errorf("risk: %s: every replica failed: %w", h.name, errors.Join(errs...))
			}
		case <-timer.C:
			if next < len(h.replicas) {
				start()
				timer.Reset(h.after)
			}
		case <-ctx.Done():
			return Signal{}, ctx.Err()
		}
	}
}
