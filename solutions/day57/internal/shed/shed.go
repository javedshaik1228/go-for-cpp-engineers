// Package shed protects payd from more work than it can finish.
//
// A server that accepts everything under overload gets slower for
// everyone: queues grow, every request waits, clients time out and retry,
// and the retries add more load. Limiter caps the requests in flight, lets
// a few wait briefly, and refuses the rest at once with 503 and
// Retry-After, which is cheap and tells well-behaved clients to back off.
//
// Deadline budgets do the same along a call chain: a request that arrives
// with too little time left is refused instead of starting work that will
// be thrown away, and each downstream call gets only a share of what's
// left.
package shed

import (
	"context"
	"errors"
	"sync/atomic"
	"time"
)

var (
	// ErrOverloaded means every slot is busy and the queue is full.
	ErrOverloaded = errors.New("shed: overloaded")
	// ErrQueueTimeout means the request waited its limit for a slot.
	ErrQueueTimeout = errors.New("shed: waited too long for a slot")
	// ErrNoBudget means the caller's deadline leaves too little time.
	ErrNoBudget = errors.New("shed: not enough time left before the deadline")
)

// Limiter admits at most MaxInFlight requests at once. Up to MaxQueue more
// wait at most QueueTimeout for a slot; beyond that, requests are refused.
type Limiter struct {
	slots        chan struct{}
	maxQueue     int64
	queueTimeout time.Duration

	waiting atomic.Int64
	shed    atomic.Int64
}

// New returns a limiter. maxInFlight must be at least 1.
func New(maxInFlight, maxQueue int, queueTimeout time.Duration) *Limiter {
	if maxInFlight < 1 {
		panic("shed: maxInFlight must be at least 1")
	}
	return &Limiter{
		slots:        make(chan struct{}, maxInFlight),
		maxQueue:     int64(max(maxQueue, 0)),
		queueTimeout: queueTimeout,
	}
}

// Acquire takes a slot, waiting in the queue if there's room. Call release
// exactly once when the work is done.
func (l *Limiter) Acquire(ctx context.Context) (release func(), err error) {
	select {
	case l.slots <- struct{}{}:
		return l.release, nil
	default:
	}
	if l.waiting.Add(1) > l.maxQueue {
		l.waiting.Add(-1)
		l.shed.Add(1)
		return nil, ErrOverloaded
	}
	defer l.waiting.Add(-1)
	t := time.NewTimer(l.queueTimeout)
	defer t.Stop()
	select {
	case l.slots <- struct{}{}:
		return l.release, nil
	case <-t.C:
		l.shed.Add(1)
		return nil, ErrQueueTimeout
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (l *Limiter) release() { <-l.slots }

// InFlight returns the requests holding a slot.
func (l *Limiter) InFlight() int { return len(l.slots) }

// Waiting returns the requests in the queue.
func (l *Limiter) Waiting() int { return int(l.waiting.Load()) }

// Shed counts the requests refused so far.
func (l *Limiter) Shed() int64 { return l.shed.Load() }

// Check returns ErrNoBudget if ctx's deadline is less than need away.
// A context without a deadline always has budget.
func Check(ctx context.Context, need time.Duration) error {
	dl, ok := ctx.Deadline()
	if ok && time.Until(dl) < need {
		return ErrNoBudget
	}
	return nil
}

// Share returns a context whose deadline is fraction of the time ctx has
// left, so one slow downstream call can't spend the whole budget and leave
// nothing for a retry or the next call. Without a deadline on ctx it
// returns a plain child.
func Share(ctx context.Context, fraction float64) (context.Context, context.CancelFunc) {
	dl, ok := ctx.Deadline()
	if !ok {
		return context.WithCancel(ctx)
	}
	left := time.Until(dl)
	return context.WithTimeout(ctx, time.Duration(float64(left)*fraction))
}
