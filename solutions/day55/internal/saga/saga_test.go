package saga_test

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"example.com/payd/internal/saga"
)

// refund is the saga payd runs for a refund: hold the amount in the
// ledger, ask the bank to refund, settle the hold, notify the merchant.
// The fakes record calls and count effects by idempotency key.
type refund struct {
	mu      sync.Mutex
	calls   []string
	effects map[string]int // key -> times the effect happened
	fail    map[string]int // step -> failures left for Do
	undoErr map[string]int // step -> failures left for Undo
	during  map[string]func()
}

func newRefund() *refund {
	return &refund{effects: map[string]int{}, fail: map[string]int{}, undoErr: map[string]int{}, during: map[string]func(){}}
}

func (r *refund) step(name string) saga.Step {
	return saga.Step{
		Name: name,
		Do: func(ctx context.Context, key string) error {
			r.mu.Lock()
			r.calls = append(r.calls, "do "+name)
			if f := r.during[name]; f != nil {
				delete(r.during, name)
				r.effects[key] = 1 // the effect happens...
				r.mu.Unlock()
				f() // ...then the process stops
				return ctx.Err()
			}
			defer r.mu.Unlock()
			if r.fail[name] > 0 {
				r.fail[name]--
				return errors.New(name + " refused")
			}
			r.effects[key] = 1 // idempotent: set, not add
			return nil
		},
		Undo: func(_ context.Context, key string) error {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.calls = append(r.calls, "undo "+name)
			if r.undoErr[name] > 0 {
				r.undoErr[name]--
				return errors.New(name + " undo unavailable")
			}
			delete(r.effects, key) // harmless if it never happened
			return nil
		},
	}
}

func (r *refund) saga(log saga.Log) *saga.Saga {
	return &saga.Saga{Log: log, Steps: []saga.Step{
		r.step("hold"), r.step("bank"), r.step("settle"), r.step("notify"),
	}}
}

func (r *refund) history() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.calls)
}

func TestSagaRunsEveryStepOnce(t *testing.T) {
	r := newRefund()
	log := saga.NewMemLog()
	s := r.saga(log)
	if err := s.Run(t.Context(), "rf_1"); err != nil {
		t.Fatal(err)
	}
	want := []string{"do hold", "do bank", "do settle", "do notify"}
	if got := r.history(); !slices.Equal(got, want) {
		t.Fatalf("calls = %v, want %v", got, want)
	}
	if st, _, _ := log.Load(t.Context(), "rf_1"); st.Status != saga.Done {
		t.Fatalf("status = %v, want done", st.Status)
	}
	if err := s.Run(t.Context(), "rf_1"); err != nil || len(r.history()) != 4 {
		t.Fatal("running a finished saga again must do nothing")
	}
}

func TestSagaCompensatesInReverseIncludingTheFailedStep(t *testing.T) {
	r := newRefund()
	r.fail["settle"] = 1
	s := r.saga(saga.NewMemLog())
	err := s.Run(t.Context(), "rf_1")
	if !errors.Is(err, saga.ErrCompensated) {
		t.Fatalf("err = %v, want ErrCompensated", err)
	}
	want := []string{"do hold", "do bank", "do settle", "undo settle", "undo bank", "undo hold"}
	if got := r.history(); !slices.Equal(got, want) {
		t.Fatalf("calls = %v, want %v", got, want)
	}
	if len(r.effects) != 0 {
		t.Fatalf("effects left after compensation: %v", r.effects)
	}
	if err := s.Run(t.Context(), "rf_1"); !errors.Is(err, saga.ErrCompensated) || len(r.history()) != 6 {
		t.Fatal("running a compensated saga again reports it and does nothing")
	}
}

func TestSagaRetriesCompensationWithBackoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRefund()
		r.fail["notify"] = 1
		r.undoErr["bank"] = 3 // the bank is down for a while
		s := r.saga(saga.NewMemLog())
		start := time.Now()
		if err := s.Run(t.Context(), "rf_1"); !errors.Is(err, saga.ErrCompensated) {
			t.Fatalf("err = %v", err)
		}
		if took := time.Since(start); took != 700*time.Millisecond {
			t.Fatalf("three failed undos took %v, want 100+200+400ms of backoff", took)
		}
		undos := 0
		for _, c := range r.history() {
			if c == "undo bank" {
				undos++
			}
		}
		if undos != 4 {
			t.Fatalf("undo bank ran %d times, want 4", undos)
		}
	})
}

func TestSagaResumesAfterACrashWithTheSameKeys(t *testing.T) {
	r := newRefund()
	log := saga.NewMemLog()
	s := r.saga(log)
	ctx, crash := context.WithCancel(t.Context())
	r.during["bank"] = crash // the bank refunds, then the process dies

	if err := s.Run(ctx, "rf_1"); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if st, _, _ := log.Load(t.Context(), "rf_1"); st.Status != saga.Running || st.Next != 1 {
		t.Fatalf("saved %+v: only hold was recorded as done", st)
	}

	if err := s.Run(t.Context(), "rf_1"); err != nil {
		t.Fatal(err)
	}
	want := []string{"do hold", "do bank", "do bank", "do settle", "do notify"}
	if got := r.history(); !slices.Equal(got, want) {
		t.Fatalf("calls = %v, want %v", got, want)
	}
	if n := r.effects[saga.Key("rf_1", "bank")]; n != 1 {
		t.Fatalf("the bank refunded %d times: the retry must reuse the key", n)
	}
}

func TestSagaResumesCompensation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRefund()
		r.fail["notify"] = 1
		r.undoErr["bank"] = 100 // the bank stays down
		log := saga.NewMemLog()
		s := r.saga(log)
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		if err := s.Run(ctx, "rf_1"); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("err = %v, want DeadlineExceeded", err)
		}
		st, _, _ := log.Load(t.Context(), "rf_1")
		if st.Status != saga.Compensating || st.Next != 2 {
			t.Fatalf("saved %+v, want compensating with bank and hold left", st)
		}

		r.mu.Lock()
		r.undoErr["bank"] = 0 // the bank is back
		r.mu.Unlock()
		if err := s.Run(t.Context(), "rf_1"); !errors.Is(err, saga.ErrCompensated) {
			t.Fatalf("err = %v", err)
		}
		h := r.history()
		if tail := h[len(h)-2:]; !slices.Equal(tail, []string{"undo bank", "undo hold"}) {
			t.Fatalf("resumed with %v, want undo bank then undo hold", tail)
		}
		seen := map[string]int{}
		for _, c := range h {
			seen[c]++
		}
		if seen["undo notify"] != 1 || seen["undo settle"] != 1 {
			t.Fatalf("finished compensations ran again after the resume: %v", h)
		}
	})
}
