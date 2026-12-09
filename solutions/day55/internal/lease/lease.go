// Package lease elects one leader among replicas with a time-limited lease,
// and hands each new leader a larger fencing token.
//
// A lease is a lock that expires: the holder renews it well before it runs
// out, and if the holder dies, the lease lapses and another replica takes
// it. Expiry is also the danger. A holder paused for longer than the lease
// (a long GC, a frozen VM, a slow disk) wakes up still believing it leads.
// The fencing token is the defence: every grant to a new holder carries a
// larger token, and the resource the leader writes to refuses any token
// smaller than the largest it has seen.
package lease

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

// Lease is a grant of name to holder until Expires.
type Lease struct {
	Name    string
	Holder  string
	Token   uint64
	Expires time.Time
}

var (
	// ErrHeld means another holder has an unexpired lease.
	ErrHeld = errors.New("lease: held by another holder")
	// ErrStaleToken means a write carried a fencing token older than one
	// the resource has already seen: its leader has been replaced.
	ErrStaleToken = errors.New("lease: stale fencing token")
)

// Store grants leases. Implementations must make Acquire atomic: two
// holders racing for a free lease never both get it.
type Store interface {
	// Acquire grants name to holder for ttl, or extends holder's unexpired
	// lease (keeping its token). A new grant gets a larger token than every
	// earlier grant of name. It returns ErrHeld while another holder's lease
	// is unexpired.
	Acquire(ctx context.Context, name, holder string, ttl time.Duration) (Lease, error)
	// Release ends holder's lease early if token is still the current one.
	Release(ctx context.Context, name, holder string, token uint64) error
}

// MemStore is a Store for replicas in one process, and for tests. It reads
// time.Now, so tests run it inside a synctest bubble.
type MemStore struct {
	mu     sync.Mutex
	leases map[string]Lease
}

// NewMemStore returns an empty store.
func NewMemStore() *MemStore {
	return &MemStore{leases: make(map[string]Lease)}
}

func (s *MemStore) Acquire(_ context.Context, name, holder string, ttl time.Duration) (Lease, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	cur, ok := s.leases[name]
	live := ok && now.Before(cur.Expires)
	switch {
	case live && cur.Holder == holder:
		cur.Expires = now.Add(ttl) // renew, same token
	case live:
		return Lease{}, fmt.Errorf("%w: %s holds %q until %s", ErrHeld, cur.Holder, name, cur.Expires.Format(time.RFC3339Nano))
	default:
		cur = Lease{Name: name, Holder: holder, Token: cur.Token + 1, Expires: now.Add(ttl)}
	}
	s.leases[name] = cur
	return cur, nil
}

func (s *MemStore) Release(_ context.Context, name, holder string, token uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, ok := s.leases[name]
	if !ok || cur.Holder != holder || cur.Token != token {
		return nil // not ours any more: nothing to release
	}
	cur.Expires = time.Time{} // expired; the token stays so the next grant is larger
	s.leases[name] = cur
	return nil
}

// Fence guards a resource with fencing tokens. The zero value is ready and
// safe for concurrent use. A database does the same with a column and
// `WHERE fence <= $token`.
type Fence struct {
	mu      sync.Mutex
	highest uint64
}

// Check admits a write carrying token, unless a larger token has been seen.
func (f *Fence) Check(token uint64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if token < f.highest {
		return fmt.Errorf("%w: %d, already saw %d", ErrStaleToken, token, f.highest)
	}
	f.highest = token
	return nil
}

// Run campaigns for name until ctx is done. Whenever holder wins the lease
// it calls lead with the lease's fencing token and a context that's
// cancelled the moment leadership is in doubt: a renewal failed, or ctx is
// done. Run waits for lead to return before campaigning again, so one Run
// never leads twice at once, and releases the lease on the way out.
//
// Renewals happen every ttl/3, so one lost renewal still leaves time to
// stop lead before the lease can pass to anyone else.
func Run(ctx context.Context, s Store, name, holder string, ttl time.Duration, lead func(ctx context.Context, token uint64)) error {
	every := ttl / 3
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		l, err := s.Acquire(ctx, name, holder, ttl)
		if err == nil {
			leadFor(ctx, s, l, ttl, t, lead)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
		}
	}
}

// leadFor runs lead while holder keeps renewing l.
func leadFor(ctx context.Context, s Store, l Lease, ttl time.Duration, t *time.Ticker, lead func(context.Context, uint64)) {
	leadCtx, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		lead(leadCtx, l.Token)
	}()
	defer func() {
		stop()
		<-done
		rel, cancel := context.WithTimeout(context.WithoutCancel(ctx), ttl/3)
		defer cancel()
		_ = s.Release(rel, l.Name, l.Holder, l.Token) // best effort: it expires anyway
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case <-done:
			return // lead gave up on its own
		case <-t.C:
			renewed, err := s.Acquire(ctx, l.Name, l.Holder, ttl)
			if err != nil || renewed.Token != l.Token {
				return
			}
		}
	}
}
