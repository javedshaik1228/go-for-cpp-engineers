package risk_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"example.com/payd/internal/money"
	"example.com/payd/internal/risk"
)

var req = risk.Request{PaymentID: "pay_1", MerchantID: "m42", Amount: money.New(10000, money.JPY), Source: "tok_ok"}

func TestEvaluateDecision(t *testing.T) {
	tests := []struct {
		name      string
		scores    []int
		wantScore int
		wantAllow bool
	}{
		{"no checkers", nil, 0, true},
		{"all low", []int{5, 12, 30}, 30, true},
		{"one high", []int{5, 85, 30}, 85, false},
		{"exactly at threshold", []int{80}, 80, false},
		{"just below", []int{79}, 79, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var checkers []risk.Checker
			for i, s := range tt.scores {
				checkers = append(checkers, risk.Static{ID: string(rune('a' + i)), Score: s})
			}
			e := &risk.Engine{Checkers: checkers, DeclineAt: 80}
			d, err := e.Evaluate(t.Context(), req)
			if err != nil {
				t.Fatalf("Evaluate: %v", err)
			}
			if d.Score != tt.wantScore || d.Allow != tt.wantAllow || len(d.Signals) != len(tt.scores) {
				t.Errorf("Decision = %+v, want score %d allow %v", d, tt.wantScore, tt.wantAllow)
			}
		})
	}
}

// Signals come back in checker order, whatever order the checks finish in.
func TestEvaluateKeepsCheckerOrder(t *testing.T) {
	e := &risk.Engine{DeclineAt: 80, Checkers: []risk.Checker{
		risk.Static{ID: "slow", Score: 1, Delay: 30 * time.Millisecond},
		risk.Static{ID: "medium", Score: 2, Delay: 15 * time.Millisecond},
		risk.Static{ID: "fast", Score: 3},
	}}
	d, err := e.Evaluate(t.Context(), req)
	if err != nil {
		t.Fatalf("Evaluate: %v", err)
	}
	for i, want := range []string{"slow", "medium", "fast"} {
		if d.Signals[i].Checker != want {
			t.Errorf("Signals[%d] = %q, want %q", i, d.Signals[i].Checker, want)
		}
	}
}

// Every checker must be in flight at the same time. Each one blocks until
// all of them have started, so a sequential Evaluate can never finish: the
// first checker would wait forever for the others. No timing assertions.
func TestEvaluateRunsChecksConcurrently(t *testing.T) {
	const n = 8
	var started atomic.Int32
	allStarted := make(chan struct{})

	var checkers []risk.Checker
	for i := range n {
		checkers = append(checkers, risk.Func(string(rune('a'+i)), func(ctx context.Context, r risk.Request) (risk.Signal, error) {
			if started.Add(1) == n {
				close(allStarted)
			}
			select {
			case <-allStarted:
				return risk.Signal{Score: 1}, nil
			case <-ctx.Done():
				return risk.Signal{}, ctx.Err()
			}
		}))
	}
	e := &risk.Engine{Checkers: checkers, DeclineAt: 80}

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	d, err := e.Evaluate(ctx, req)
	if err != nil {
		t.Fatalf("Evaluate: %v (are the checks running one at a time?)", err)
	}
	if got := started.Load(); got != n || len(d.Signals) != n {
		t.Errorf("started %d checks, got %d signals; want %d", got, len(d.Signals), n)
	}
	for _, s := range d.Signals {
		if s.Checker == "" {
			t.Errorf("Evaluate must fill in Signal.Checker from Name(): %+v", s)
		}
	}
}

func TestEvaluateErrors(t *testing.T) {
	boom := errors.New("vendor down")
	e := &risk.Engine{DeclineAt: 80, Checkers: []risk.Checker{
		risk.Static{ID: "ok", Score: 1},
		risk.Static{ID: "broken", Err: boom},
	}}
	_, err := e.Evaluate(t.Context(), req)
	if !errors.Is(err, boom) {
		t.Fatalf("error = %v, want it to wrap the checker's error", err)
	}
}

func TestStaticHonoursCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := risk.Static{ID: "slow", Delay: time.Hour}.Check(ctx, req)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want context.Canceled", err)
	}
}
