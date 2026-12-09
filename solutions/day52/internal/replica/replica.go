// Package replica gives readers of an asynchronously replicated store
// read-your-writes consistency.
//
// The primary numbers every write with a log sequence number (LSN) and
// replicas apply the change log in order, some time later. A write returns
// its LSN to the client as a token; a read that carries the token is served
// by the replica only once the replica has applied that LSN, and by the
// primary until then. Reads without a token take whatever the replica has,
// which is the eventual consistency everyone else gets.
package replica

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

// LSN is a log sequence number: the position of a write in the primary's
// change log. The first write is 1.
type LSN uint64

// Change is one write in the change log.
type Change struct {
	LSN   LSN
	Key   string
	Value string
}

// Primary takes every write. It's safe for concurrent use.
type Primary struct {
	mu   sync.RWMutex
	data map[string]string
	log  []Change
}

// NewPrimary returns an empty primary.
func NewPrimary() *Primary {
	return &Primary{data: make(map[string]string)}
}

// Put writes key and returns the write's LSN.
func (p *Primary) Put(key, value string) LSN {
	p.mu.Lock()
	defer p.mu.Unlock()
	lsn := LSN(len(p.log) + 1)
	p.data[key] = value
	p.log = append(p.log, Change{LSN: lsn, Key: key, Value: value})
	return lsn
}

// Get reads the latest value of key.
func (p *Primary) Get(key string) (string, bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	v, ok := p.data[key]
	return v, ok
}

// Since returns the changes after lsn, in order, as a copy.
func (p *Primary) Since(lsn LSN) []Change {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if int(lsn) >= len(p.log) {
		return nil
	}
	return append([]Change(nil), p.log[lsn:]...)
}

// ErrGap is returned by Apply when changes skip an LSN: applying them would
// leave the replica with a hole that no later change fills.
var ErrGap = errors.New("replica: gap in the change log")

// Replica applies the primary's change log some time after the writes. It's
// safe for concurrent use.
type Replica struct {
	mu      sync.RWMutex
	data    map[string]string
	applied LSN
}

// NewReplica returns an empty replica that has applied nothing.
func NewReplica() *Replica {
	return &Replica{data: make(map[string]string)}
}

// Apply applies changes in order. Changes at or below Applied are skipped,
// so replaying a batch is harmless. A gap stops the batch with ErrGap,
// keeping what was applied before it.
func (r *Replica) Apply(changes []Change) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, c := range changes {
		switch {
		case c.LSN <= r.applied:
			continue
		case c.LSN != r.applied+1:
			return fmt.Errorf("%w: have %d, got %d", ErrGap, r.applied, c.LSN)
		}
		r.data[c.Key] = c.Value
		r.applied = c.LSN
	}
	return nil
}

// Applied returns the LSN of the last change applied.
func (r *Replica) Applied() LSN {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.applied
}

// Get reads key as of Applied.
func (r *Replica) Get(key string) (string, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	v, ok := r.data[key]
	return v, ok
}

// Source says which copy served a read.
type Source int

const (
	FromReplica Source = iota
	FromPrimary
)

func (s Source) String() string {
	if s == FromPrimary {
		return "primary"
	}
	return "replica"
}

// Router sends reads to the replica when it's fresh enough for the reader.
type Router struct {
	Primary *Primary
	Replica *Replica
}

// Get reads key for a client whose last write had LSN after (0 for a client
// that hasn't written). The read sees that write, from the replica if it has
// applied it, or else from the primary.
func (r *Router) Get(key string, after LSN) (string, bool, Source) {
	if r.Replica.Applied() >= after {
		v, ok := r.Replica.Get(key)
		return v, ok, FromReplica
	}
	v, ok := r.Primary.Get(key)
	return v, ok, FromPrimary
}

// Follow ships the primary's changes to the replica every interval until
// ctx is done, which is when it returns ctx's error. The interval is the
// replication lag a reader without a token can see.
func Follow(ctx context.Context, p *Primary, r *Replica, interval time.Duration) error {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
			if err := r.Apply(p.Since(r.Applied())); err != nil {
				return err
			}
		}
	}
}
