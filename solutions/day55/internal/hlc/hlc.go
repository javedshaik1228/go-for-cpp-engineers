// Package hlc orders events across replicas whose wall clocks disagree.
//
// Lamport is the classic logical clock: a counter that only moves forward
// and jumps past any counter it hears about. It orders causally related
// events but says nothing about real time.
//
// Clock is a hybrid logical clock (Kulkarni et al., 2014): a timestamp is a
// wall-clock reading plus a logical counter. It stays within the maximum
// clock offset of real time, never goes backwards when the local clock
// does, and every event that causally follows another gets a larger
// timestamp. CockroachDB and YugabyteDB order transactions this way.
package hlc

import (
	"errors"
	"fmt"
	"sync"
	"time"
)

// Lamport is a logical clock. The zero value is ready to use and safe for
// concurrent use.
type Lamport struct {
	mu sync.Mutex
	t  uint64
}

// Tick records a local event or a send, and returns its time.
func (l *Lamport) Tick() uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.t++
	return l.t
}

// Witness records receiving a message stamped remote, and returns the
// time of the receive event: later than both clocks.
func (l *Lamport) Witness(remote uint64) uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.t = max(l.t, remote) + 1
	return l.t
}

// Timestamp is a hybrid logical clock reading: Wall is nanoseconds since
// the Unix epoch, Logical orders events that share a Wall value.
type Timestamp struct {
	Wall    int64
	Logical uint32
}

// Compare returns -1, 0 or +1 as t is before, equal to or after u.
func (t Timestamp) Compare(u Timestamp) int {
	switch {
	case t.Wall < u.Wall:
		return -1
	case t.Wall > u.Wall:
		return 1
	case t.Logical < u.Logical:
		return -1
	case t.Logical > u.Logical:
		return 1
	}
	return 0
}

// Less reports whether t is before u.
func (t Timestamp) Less(u Timestamp) bool { return t.Compare(u) < 0 }

// IsZero reports whether t is the zero timestamp, before every reading.
func (t Timestamp) IsZero() bool { return t == Timestamp{} }

func (t Timestamp) String() string {
	return fmt.Sprintf("%s+%d", time.Unix(0, t.Wall).UTC().Format(time.RFC3339Nano), t.Logical)
}

// ErrClockSkew is returned by Update when a remote timestamp is further in
// the future than the clock allows: its sender's clock is broken, and
// following it would drag every timestamp forward with it.
var ErrClockSkew = errors.New("hlc: remote clock is too far ahead")

// Clock is a hybrid logical clock, safe for concurrent use.
type Clock struct {
	now       func() int64
	maxOffset time.Duration

	mu   sync.Mutex
	last Timestamp
}

// New returns a clock reading physical time from now, in nanoseconds since
// the epoch (nil means time.Now). Update refuses remote timestamps more than
// maxOffset ahead of the physical clock; zero disables the check.
func New(now func() int64, maxOffset time.Duration) *Clock {
	if now == nil {
		now = func() int64 { return time.Now().UnixNano() }
	}
	return &Clock{now: now, maxOffset: maxOffset}
}

// Now returns a timestamp for a local event or a send. Each call returns a
// larger timestamp than the one before, even if the wall clock stepped back.
func (c *Clock) Now() Timestamp {
	c.mu.Lock()
	defer c.mu.Unlock()
	pt := c.now()
	if pt > c.last.Wall {
		c.last = Timestamp{Wall: pt}
	} else {
		c.last.Logical++
	}
	return c.last
}

// Update records receiving a message stamped remote and returns the
// receive event's timestamp, which is after both remote and every earlier
// reading of this clock.
func (c *Clock) Update(remote Timestamp) (Timestamp, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	pt := c.now()
	if c.maxOffset > 0 && remote.Wall-pt > int64(c.maxOffset) {
		return c.last, fmt.Errorf("%w: %v ahead", ErrClockSkew, time.Duration(remote.Wall-pt))
	}
	switch {
	case pt > c.last.Wall && pt > remote.Wall:
		c.last = Timestamp{Wall: pt}
	case remote.Wall > c.last.Wall:
		c.last = Timestamp{Wall: remote.Wall, Logical: remote.Logical + 1}
	case c.last.Wall > remote.Wall:
		c.last.Logical++
	default: // equal walls
		c.last.Logical = max(c.last.Logical, remote.Logical) + 1
	}
	return c.last, nil
}
