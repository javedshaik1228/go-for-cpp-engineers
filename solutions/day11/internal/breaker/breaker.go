// Package breaker is a circuit breaker built on atomics: after Threshold
// consecutive failures it opens and rejects calls without making them; after
// OpenFor it lets one probe through (half-open), and that probe's result
// closes or re-opens it.
package breaker

import (
	"errors"
	"strconv"
	"sync/atomic"
	"time"
)

// ErrOpen is returned by Do when the breaker rejects a call.
var ErrOpen = errors.New("breaker: open")

// State is the breaker's state.
type State int32

const (
	Closed   State = iota // calls flow; failures are counted
	Open                  // calls are rejected until the cooldown ends
	HalfOpen              // one probe call is allowed
)

func (s State) String() string {
	switch s {
	case Closed:
		return "closed"
	case Open:
		return "open"
	case HalfOpen:
		return "half-open"
	}
	return "State(" + strconv.Itoa(int(s)) + ")"
}

// Breaker is safe for concurrent use. Every field is an atomic, and every
// transition is a compare-and-swap, so concurrent callers agree on exactly
// one winner for each transition (only one goroutine opens the breaker,
// only one gets the half-open probe).
type Breaker struct {
	threshold int32
	openFor   time.Duration
	epoch     time.Time // monotonic reference point for openedAt

	state    atomic.Int32
	failures atomic.Int32 // consecutive, while closed
	openedAt atomic.Int64 // nanoseconds since epoch, monotonic
	probing  atomic.Bool  // a half-open probe is in flight
	onChange func(from, to State)
}

// New returns a closed breaker. onChange, if non-nil, is called after each
// transition (for logging or a state gauge); keep it fast.
func New(threshold int, openFor time.Duration, onChange func(from, to State)) *Breaker {
	if threshold < 1 {
		panic("breaker: threshold must be at least 1")
	}
	return &Breaker{threshold: int32(threshold), openFor: openFor, epoch: time.Now(), onChange: onChange}
}

// State returns the current state.
func (b *Breaker) State() State { return State(b.state.Load()) }

// now reads the monotonic clock: wall-clock jumps can't end a cooldown early.
func (b *Breaker) now() int64 { return int64(time.Since(b.epoch)) }

// Allow reports whether a call may proceed. Every allowed call must be
// followed by exactly one Success or Failure.
func (b *Breaker) Allow() bool {
	switch State(b.state.Load()) {
	case Closed:
		return true
	case Open:
		if b.now()-b.openedAt.Load() < int64(b.openFor) {
			return false
		}
		// Cooldown over: one goroutine wins the move to half-open.
		if b.transition(Open, HalfOpen) {
			b.probing.Store(true)
			return true
		}
		return b.tryProbe()
	default: // HalfOpen
		return b.tryProbe()
	}
}

func (b *Breaker) tryProbe() bool {
	return b.state.Load() == int32(HalfOpen) && b.probing.CompareAndSwap(false, true)
}

// Success records a successful call.
func (b *Breaker) Success() {
	b.failures.Store(0)
	if b.transition(HalfOpen, Closed) {
		b.probing.Store(false)
	}
}

// Failure records a failed call.
func (b *Breaker) Failure() {
	if b.transition(HalfOpen, Open) { // the probe failed: back to open
		b.openedAt.Store(b.now())
		b.probing.Store(false)
		return
	}
	if b.failures.Add(1) >= b.threshold && b.transition(Closed, Open) {
		b.openedAt.Store(b.now())
	}
}

// Do runs fn if the breaker allows it and records the result. isFailure
// decides which errors count against the dependency: a 4xx-style "your
// request was bad" error shouldn't open the breaker. nil means every error
// counts.
func (b *Breaker) Do(fn func() error, isFailure func(error) bool) error {
	if !b.Allow() {
		return ErrOpen
	}
	err := fn()
	if err != nil && (isFailure == nil || isFailure(err)) {
		b.Failure()
	} else {
		b.Success()
	}
	return err
}

func (b *Breaker) transition(from, to State) bool {
	if !b.state.CompareAndSwap(int32(from), int32(to)) {
		return false
	}
	if to == Open {
		b.failures.Store(0)
	}
	if b.onChange != nil {
		b.onChange(from, to)
	}
	return true
}
