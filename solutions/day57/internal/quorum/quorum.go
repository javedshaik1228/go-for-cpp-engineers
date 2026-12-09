// Package quorum replicates each key to N replicas, Dynamo style. A write
// succeeds once W replicas acknowledge it and a read asks R replicas and
// keeps the newest answer. When R + W > N every read quorum overlaps every
// write quorum in at least one replica, so a read sees the latest
// acknowledged write even with replicas down.
//
// Versions are hybrid logical clock timestamps, so "newest" means the last
// write in causal order, and concurrent writes resolve last-writer-wins.
// A read that sees stale replicas writes the newest value back to them
// (read repair).
package quorum

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"example.com/payd/internal/hlc"
)

// Versioned is a value with the timestamp of the write that made it.
type Versioned struct {
	Value   string
	Version hlc.Timestamp
}

// Replica is one copy of the data, usually across the network.
type Replica interface {
	// Get returns key's value, or ok == false if this replica has none.
	Get(ctx context.Context, key string) (v Versioned, ok bool, err error)
	// Put stores v unless the replica already has a newer version.
	Put(ctx context.Context, key string, v Versioned) error
}

// ErrDown is what a MemReplica returns while it's down.
var ErrDown = errors.New("quorum: replica is down")

// MemReplica is an in-memory Replica that a test can take down.
type MemReplica struct {
	mu   sync.Mutex
	data map[string]Versioned
	down bool
}

// NewMemReplica returns an empty, running replica.
func NewMemReplica() *MemReplica { return &MemReplica{data: make(map[string]Versioned)} }

// SetDown takes the replica down (every call fails) or brings it back.
func (r *MemReplica) SetDown(down bool) {
	r.mu.Lock()
	r.down = down
	r.mu.Unlock()
}

func (r *MemReplica) Get(_ context.Context, key string) (Versioned, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.down {
		return Versioned{}, false, ErrDown
	}
	v, ok := r.data[key]
	return v, ok, nil
}

func (r *MemReplica) Put(_ context.Context, key string, v Versioned) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.down {
		return ErrDown
	}
	if cur, ok := r.data[key]; ok && !cur.Version.Less(v.Version) {
		return nil // already as new or newer
	}
	r.data[key] = v
	return nil
}

// ErrNoQuorum means too few replicas answered.
var ErrNoQuorum = errors.New("quorum: not enough replicas answered")

// Store reads and writes through a quorum of its replicas.
type Store struct {
	replicas []Replica
	w, r     int
	clock    *hlc.Clock
}

// New returns a store over replicas (N = len(replicas)) that writes to W
// and reads from R of them. W and R must be between 1 and N.
func New(replicas []Replica, w, r int, clock *hlc.Clock) (*Store, error) {
	n := len(replicas)
	if w < 1 || w > n || r < 1 || r > n {
		return nil, fmt.Errorf("quorum: W=%d and R=%d must be between 1 and N=%d", w, r, n)
	}
	return &Store{replicas: replicas, w: w, r: r, clock: clock}, nil
}

// Strong reports whether R + W > N: every read overlaps the last write.
func (s *Store) Strong() bool { return s.r+s.w > len(s.replicas) }

// Put writes key to every replica in parallel and succeeds once W have
// acknowledged. It waits for all of them (or ctx) before returning, so a
// slow replica can't leak a goroutine.
func (s *Store) Put(ctx context.Context, key, value string) error {
	v := Versioned{Value: value, Version: s.clock.Now()}
	errs := make([]error, len(s.replicas))
	var wg sync.WaitGroup
	for i, rep := range s.replicas {
		wg.Go(func() { errs[i] = rep.Put(ctx, key, v) })
	}
	wg.Wait()
	acks := 0
	for _, err := range errs {
		if err == nil {
			acks++
		}
	}
	if acks < s.w {
		return fmt.Errorf("%w: %d of %d acknowledged the write, need W=%d: %w",
			ErrNoQuorum, acks, len(s.replicas), s.w, errors.Join(errs...))
	}
	return nil
}

type answer struct {
	rep Replica
	v   Versioned
	ok  bool
	err error
}

// Get asks every replica, needs R answers, and returns the newest value
// among them. Replicas that answered with an older version, or none, get
// the newest written back before Get returns.
func (s *Store) Get(ctx context.Context, key string) (string, bool, error) {
	answers := make([]answer, len(s.replicas))
	var wg sync.WaitGroup
	for i, rep := range s.replicas {
		wg.Go(func() {
			v, ok, err := rep.Get(ctx, key)
			answers[i] = answer{rep, v, ok, err}
		})
	}
	wg.Wait()

	var newest Versioned
	found, n := false, 0
	var errs []error
	for _, a := range answers {
		if a.err != nil {
			errs = append(errs, a.err)
			continue
		}
		n++
		if a.ok && (!found || newest.Version.Less(a.v.Version)) {
			newest, found = a.v, true
		}
	}
	if n < s.r {
		return "", false, fmt.Errorf("%w: %d of %d answered the read, need R=%d: %w",
			ErrNoQuorum, n, len(s.replicas), s.r, errors.Join(errs...))
	}
	if !found {
		return "", false, nil
	}
	for _, a := range answers {
		if a.err == nil && (!a.ok || a.v.Version.Less(newest.Version)) {
			_ = a.rep.Put(ctx, key, newest) // read repair, best effort
		}
	}
	// The clock moves past what we read, so our next write is newer still.
	_, _ = s.clock.Update(newest.Version)
	return newest.Value, true, nil
}
