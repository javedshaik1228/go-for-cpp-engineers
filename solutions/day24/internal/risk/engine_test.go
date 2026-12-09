package risk_test

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"go.uber.org/goleak"

	"example.com/payd/internal/money"
	"example.com/payd/internal/risk"
)

// Fail the package's tests if any goroutine is still running after the
// last test: a leaked check, timer or hedge.
func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

func request(minor int64) risk.Request {
	return risk.Request{PaymentID: "pay_1", MerchantID: "m42", Amount: money.New(minor, money.JPY), Source: "tok_ok"}
}

var req = request(10000)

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
		{"at threshold", []int{80}, 80, false},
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
			if d.Score != tt.wantScore || d.Allow != tt.wantAllow || len(d.Missing) != 0 {
				t.Errorf("Decision = %+v", d)
			}
		})
	}
}

// The deadline: in a synctest bubble, time only moves when every goroutine
// is blocked, so these multi-second waits take microseconds of real time.
func TestEvaluateDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := &risk.Engine{
			DeclineAt:    80,
			Timeout:      300 * time.Millisecond,
			FailClosedAt: 50000, // ¥50,000
			Checkers: []risk.Checker{
				risk.Static{ID: "rules", Score: 10, Delay: 50 * time.Millisecond},
				risk.Static{ID: "vendor", Score: 10, Delay: 10 * time.Second}, // never makes it
			},
		}
		start := time.Now()

		// Small payment: fail open on the signals that arrived.
		d, err := e.Evaluate(t.Context(), request(10000))
		if err != nil {
			t.Fatalf("Evaluate: %v", err)
		}
		if elapsed := time.Since(start); elapsed != 300*time.Millisecond {
			t.Errorf("Evaluate took %v of fake time, want exactly the 300ms timeout", elapsed)
		}
		if !d.Allow || !slices.Equal(d.Missing, []string{"vendor"}) || d.Signals[0].Checker != "rules" {
			t.Errorf("small payment: Decision = %+v, want allowed with vendor missing", d)
		}

		// Large payment: fail closed.
		d, err = e.Evaluate(t.Context(), request(50000))
		if err != nil {
			t.Fatalf("Evaluate: %v", err)
		}
		if d.Allow || d.Reason == "" {
			t.Errorf("large payment: Decision = %+v, want declined for missing signals", d)
		}
	})
}

func TestEvaluateFailingChecker(t *testing.T) {
	e := &risk.Engine{DeclineAt: 80, FailClosedAt: 1_000_000, Checkers: []risk.Checker{
		risk.Static{ID: "ok", Score: 1},
		risk.Static{ID: "broken", Err: errors.New("vendor down")},
	}}
	d, err := e.Evaluate(t.Context(), req)
	if err != nil {
		t.Fatalf("a failing checker is a missing signal, not an error: %v", err)
	}
	if !d.Allow || !slices.Equal(d.Missing, []string{"broken"}) {
		t.Errorf("Decision = %+v", d)
	}
}

func TestEvaluateCallerCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	e := &risk.Engine{DeclineAt: 80, Checkers: []risk.Checker{risk.Static{ID: "slow", Delay: time.Hour}}}
	if _, err := e.Evaluate(ctx, req); !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want context.Canceled when the caller gives up", err)
	}
}

func TestEvaluateBoundsConcurrency(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var inFlight, peak atomic.Int32
		slow := func(ctx context.Context, _ risk.Request) (risk.Signal, error) {
			n := inFlight.Add(1)
			defer inFlight.Add(-1)
			for {
				p := peak.Load()
				if n <= p || peak.CompareAndSwap(p, n) {
					break
				}
			}
			select {
			case <-time.After(100 * time.Millisecond):
				return risk.Signal{Score: 1}, nil
			case <-ctx.Done():
				return risk.Signal{}, ctx.Err()
			}
		}
		var checkers []risk.Checker
		for i := range 10 {
			checkers = append(checkers, risk.Func(string(rune('a'+i)), slow))
		}
		e := &risk.Engine{Checkers: checkers, DeclineAt: 80, MaxInFlight: 3}
		start := time.Now()
		d, err := e.Evaluate(t.Context(), req)
		if err != nil || len(d.Missing) != 0 {
			t.Fatalf("Evaluate = %+v, %v", d, err)
		}
		if got := peak.Load(); got != 3 {
			t.Errorf("peak concurrency = %d, want MaxInFlight = 3", got)
		}
		// 10 checks, 3 at a time, 100ms each: 4 rounds.
		if elapsed := time.Since(start); elapsed != 400*time.Millisecond {
			t.Errorf("took %v of fake time, want 400ms", elapsed)
		}
	})
}

func TestHedgedFastPrimary(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var backupCalls atomic.Int32
		primary := risk.Static{ID: "p", Score: 7, Delay: 20 * time.Millisecond}
		backup := risk.Func("b", func(ctx context.Context, _ risk.Request) (risk.Signal, error) {
			backupCalls.Add(1)
			return risk.Signal{Score: 99}, nil
		})
		h := risk.Hedged("velocity", 50*time.Millisecond, primary, backup)
		sig, err := h.Check(t.Context(), req)
		if err != nil || sig.Score != 7 || sig.Checker != "velocity" {
			t.Errorf("Check = %+v, %v", sig, err)
		}
		if n := backupCalls.Load(); n != 0 {
			t.Errorf("backup called %d times; a fast primary must not trigger the hedge", n)
		}
	})
}

func TestHedgedSlowPrimary(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var primaryCancelled atomic.Bool
		primary := risk.Func("p", func(ctx context.Context, _ risk.Request) (risk.Signal, error) {
			select {
			case <-time.After(time.Second):
				return risk.Signal{Score: 1}, nil
			case <-ctx.Done():
				primaryCancelled.Store(true)
				return risk.Signal{}, ctx.Err()
			}
		})
		backup := risk.Static{ID: "b", Score: 42, Delay: 30 * time.Millisecond}
		h := risk.Hedged("velocity", 50*time.Millisecond, primary, backup)

		start := time.Now()
		sig, err := h.Check(t.Context(), req)
		if err != nil || sig.Score != 42 {
			t.Fatalf("Check = %+v, %v; want the backup's answer", sig, err)
		}
		if elapsed := time.Since(start); elapsed != 80*time.Millisecond {
			t.Errorf("answer after %v, want 50ms hedge delay + 30ms backup", elapsed)
		}
		synctest.Wait() // let the losing primary observe cancellation
		if !primaryCancelled.Load() {
			t.Error("the slow primary should be cancelled once the backup wins")
		}
	})
}

func TestHedgedFailingPrimaryStartsBackupAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		primary := risk.Static{ID: "p", Err: errors.New("connection refused")}
		backup := risk.Static{ID: "b", Score: 5}
		h := risk.Hedged("velocity", time.Hour, primary, backup)
		start := time.Now()
		sig, err := h.Check(t.Context(), req)
		if err != nil || sig.Score != 5 || time.Since(start) != 0 {
			t.Errorf("Check = %+v, %v after %v; want the backup immediately", sig, err, time.Since(start))
		}
		all := risk.Hedged("x", time.Millisecond, primary, risk.Static{ID: "c", Err: errors.New("timeout")})
		if _, err := all.Check(t.Context(), req); err == nil {
			t.Error("every replica failing must be an error")
		}
	})
}

// Hedges plug into the engine like any other checker.
func TestEngineWithHedgedChecker(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := &risk.Engine{DeclineAt: 80, Timeout: 200 * time.Millisecond, Checkers: []risk.Checker{
			risk.Hedged("vendor", 40*time.Millisecond,
				risk.Static{ID: "vendor-a", Score: 90, Delay: time.Second},
				risk.Static{ID: "vendor-b", Score: 85, Delay: 10 * time.Millisecond}),
		}}
		d, err := e.Evaluate(t.Context(), req)
		if err != nil || d.Allow || d.Score != 85 || len(d.Missing) != 0 {
			t.Errorf("Decision = %+v, %v; want declined on the hedge's score", d, err)
		}
	})
}
