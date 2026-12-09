// Package saga runs a business transaction that spans services as a
// sequence of local steps, each with a compensating step that undoes it.
//
// Two-phase commit would lock resources in every service until a
// coordinator decides, and blocks if the coordinator dies. A saga commits
// each step on its own and, if a later step fails, runs the compensations
// of the earlier ones in reverse. The system is briefly inconsistent in
// between (a refund held in the ledger but not yet sent to the bank), so
// each step must be safe to observe half-done.
//
// The saga's progress is saved in a Log after every step, so a crashed
// process picks up where it stopped. A step can therefore run twice (it
// finished, then the process died before saving), and every Do and Undo
// gets an idempotency key that's the same on every run.
package saga

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

// Step is one local transaction and its compensation.
type Step struct {
	Name string
	// Do performs the step. It may run more than once with the same key.
	Do func(ctx context.Context, key string) error
	// Undo compensates Do. It runs for every completed step, and also for
	// the step that failed, since a failed call may still have taken effect
	// (a timeout after the bank refunded). So it must be idempotent and
	// harmless if Do never happened. Run retries it until it succeeds.
	// Nil means there is nothing to undo.
	Undo func(ctx context.Context, key string) error
}

// Status is where a saga stands.
type Status int

const (
	Running      Status = iota // doing steps
	Compensating               // undoing them after a failure
	Done                       // every step succeeded
	Compensated                // a step failed and everything was undone
)

func (s Status) String() string {
	return [...]string{"running", "compensating", "done", "compensated"}[s]
}

// State is a saga's saved progress. While running, Next is the number of
// steps done; while compensating, the number still to undo.
type State struct {
	Status Status
	Next   int
	Err    string // why it's compensating
}

// Log saves saga progress. A real one is a table written in the same
// database as the first step.
type Log interface {
	Load(ctx context.Context, id string) (State, bool, error)
	Save(ctx context.Context, id string, s State) error
}

// MemLog is a Log in memory, safe for concurrent use.
type MemLog struct {
	mu sync.Mutex
	m  map[string]State
}

// NewMemLog returns an empty log.
func NewMemLog() *MemLog { return &MemLog{m: make(map[string]State)} }

func (l *MemLog) Load(_ context.Context, id string) (State, bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	s, ok := l.m[id]
	return s, ok, nil
}

func (l *MemLog) Save(_ context.Context, id string, s State) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.m[id] = s
	return nil
}

// ErrCompensated is returned by Run when a step failed and the saga was
// rolled back.
var ErrCompensated = errors.New("saga: compensated")

// Saga is a list of steps and where to record progress.
type Saga struct {
	Steps []Step
	Log   Log
	// Compensations are retried with exponential backoff from Backoff
	// (default 100ms) up to MaxBackoff (default 5s).
	Backoff, MaxBackoff time.Duration
}

// Key is the idempotency key Do and Undo get for saga id's step.
func Key(id, step string) string { return id + "/" + step }

// Run runs saga id, or resumes it from its saved state. It returns nil when
// every step succeeded, an error wrapping ErrCompensated when the saga was
// rolled back, or ctx's error if ctx ended first, in which case calling Run
// again carries on.
func (s *Saga) Run(ctx context.Context, id string) error {
	st, _, err := s.Log.Load(ctx, id)
	if err != nil {
		return err
	}
	for st.Status == Running && st.Next < len(s.Steps) {
		step := s.Steps[st.Next]
		if err := step.Do(ctx, Key(id, step.Name)); err != nil {
			if ctx.Err() != nil {
				return ctx.Err() // interrupted, not failed: resume later
			}
			// Undo the failed step too: it may have half happened.
			st = State{Status: Compensating, Next: st.Next + 1, Err: fmt.Sprintf("%s: %v", step.Name, err)}
		} else {
			st.Next++
		}
		if err := s.Log.Save(ctx, id, st); err != nil {
			return err
		}
	}
	if st.Status == Running {
		st = State{Status: Done}
		return s.Log.Save(ctx, id, st)
	}
	for st.Status == Compensating && st.Next > 0 {
		step := s.Steps[st.Next-1]
		if step.Undo != nil {
			if err := s.retry(ctx, func() error { return step.Undo(ctx, Key(id, step.Name)) }); err != nil {
				return err
			}
		}
		st.Next--
		if err := s.Log.Save(ctx, id, st); err != nil {
			return err
		}
	}
	if st.Status == Compensating {
		st.Status = Compensated
		if err := s.Log.Save(ctx, id, st); err != nil {
			return err
		}
	}
	if st.Status == Compensated {
		return fmt.Errorf("%w: %s", ErrCompensated, st.Err)
	}
	return nil
}

// retry calls fn until it succeeds or ctx ends.
func (s *Saga) retry(ctx context.Context, fn func() error) error {
	wait, most := s.Backoff, s.MaxBackoff
	if wait <= 0 {
		wait = 100 * time.Millisecond
	}
	if most <= 0 {
		most = 5 * time.Second
	}
	for {
		if fn() == nil {
			return nil
		}
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return ctx.Err()
		case <-t.C:
		}
		wait = min(2*wait, most)
	}
}
