package lease_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"example.com/payd/internal/lease"
)

const ttl = 3 * time.Second

func TestLeaseGrantsOneHolderAtATime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := lease.NewMemStore()
		ctx := t.Context()

		a, err := s.Acquire(ctx, "relay", "a", ttl)
		if err != nil || a.Token != 1 {
			t.Fatalf("a's first grant = %+v, %v; want token 1", a, err)
		}
		if _, err := s.Acquire(ctx, "relay", "b", ttl); !errors.Is(err, lease.ErrHeld) {
			t.Fatalf("b while a holds: err = %v, want ErrHeld", err)
		}

		time.Sleep(2 * time.Second)
		renewed, err := s.Acquire(ctx, "relay", "a", ttl)
		if err != nil || renewed.Token != 1 {
			t.Fatalf("a's renewal = %+v, %v; want the same token 1", renewed, err)
		}
		time.Sleep(2 * time.Second) // 4s after the first grant, 2s after the renewal
		if _, err := s.Acquire(ctx, "relay", "b", ttl); !errors.Is(err, lease.ErrHeld) {
			t.Fatalf("the renewal should have extended a's lease: err = %v", err)
		}

		time.Sleep(ttl) // a stops renewing
		b, err := s.Acquire(ctx, "relay", "b", ttl)
		if err != nil || b.Token != 2 {
			t.Fatalf("b after a's lease lapsed = %+v, %v; want token 2", b, err)
		}
		if _, err := s.Acquire(ctx, "relay", "a", ttl); !errors.Is(err, lease.ErrHeld) {
			t.Fatalf("a after losing the lease: err = %v, want ErrHeld", err)
		}
	})
}

func TestLeaseReleaseLetsTheNextHolderInWithALargerToken(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := lease.NewMemStore()
		ctx := t.Context()
		a, _ := s.Acquire(ctx, "relay", "a", ttl)
		if err := s.Release(ctx, "relay", "b", a.Token); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Acquire(ctx, "relay", "b", ttl); !errors.Is(err, lease.ErrHeld) {
			t.Fatal("b released a lease it never held")
		}
		if err := s.Release(ctx, "relay", "a", a.Token); err != nil {
			t.Fatal(err)
		}
		b, err := s.Acquire(ctx, "relay", "b", ttl)
		if err != nil || b.Token != 2 {
			t.Fatalf("b after a released = %+v, %v; want token 2", b, err)
		}
		if _, err := s.Acquire(ctx, "other", "a", ttl); err != nil {
			t.Fatalf("leases with different names are independent: %v", err)
		}
	})
}

func TestFenceRejectsAPausedLeader(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := lease.NewMemStore()
		ctx := t.Context()
		var fence lease.Fence

		a, _ := s.Acquire(ctx, "relay", "a", ttl)
		if err := fence.Check(a.Token); err != nil {
			t.Fatal(err)
		}

		time.Sleep(10 * time.Second) // a is paused in a GC or a frozen VM

		b, err := s.Acquire(ctx, "relay", "b", ttl)
		if err != nil {
			t.Fatal(err)
		}
		if err := fence.Check(b.Token); err != nil {
			t.Fatalf("the new leader's write: %v", err)
		}
		if err := fence.Check(a.Token); !errors.Is(err, lease.ErrStaleToken) {
			t.Fatalf("the paused leader woke up and wrote: err = %v, want ErrStaleToken", err)
		}
		if err := fence.Check(b.Token); err != nil {
			t.Fatalf("the current leader writes again: %v", err)
		}
	})
}

// leaders counts how many replicas are inside lead at once.
type leaders struct {
	now, most atomic.Int32
	tokens    sync.Map // holder -> []uint64
}

func (l *leaders) lead(holder string) func(context.Context, uint64) {
	return func(ctx context.Context, token uint64) {
		n := l.now.Add(1)
		for {
			m := l.most.Load()
			if n <= m || l.most.CompareAndSwap(m, n) {
				break
			}
		}
		prev, _ := l.tokens.LoadOrStore(holder, []uint64{})
		l.tokens.Store(holder, append(prev.([]uint64), token))
		<-ctx.Done()
		l.now.Add(-1)
	}
}

func TestRunElectsOneLeaderAndFailsOver(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := lease.NewMemStore()
		var l leaders
		stops := map[string]context.CancelFunc{}
		var wg sync.WaitGroup
		for _, h := range []string{"a", "b", "c"} {
			ctx, stop := context.WithCancel(t.Context())
			stops[h] = stop
			wg.Go(func() { _ = lease.Run(ctx, s, "relay", h, ttl, l.lead(h)) })
		}

		time.Sleep(time.Minute)
		if l.now.Load() != 1 {
			t.Fatalf("%d replicas lead after a minute, want exactly 1", l.now.Load())
		}
		first := holderOf(&l)

		stops[first]() // the leader's replica shuts down
		time.Sleep(2 * ttl)
		if l.now.Load() != 1 {
			t.Fatalf("%d replicas lead after the leader stopped, want 1", l.now.Load())
		}
		second := holderOf(&l)
		if second == first {
			t.Fatal("the stopped replica is still leading")
		}
		if tok := lastToken(&l, second); tok <= lastToken(&l, first) {
			t.Fatalf("the new leader's token %d isn't larger than the old one's", tok)
		}

		for _, stop := range stops {
			stop()
		}
		wg.Wait()
		if l.most.Load() != 1 {
			t.Fatalf("at some point %d replicas led at once", l.most.Load())
		}
	})
}

// flaky cuts one holder off from the store while broken is set.
type flaky struct {
	lease.Store
	holder string
	broken atomic.Bool
}

func (f *flaky) Acquire(ctx context.Context, name, holder string, ttl time.Duration) (lease.Lease, error) {
	if holder == f.holder && f.broken.Load() {
		return lease.Lease{}, errors.New("network partition")
	}
	return f.Store.Acquire(ctx, name, holder, ttl)
}

func (f *flaky) Release(ctx context.Context, name, holder string, token uint64) error {
	if holder == f.holder && f.broken.Load() {
		return errors.New("network partition")
	}
	return f.Store.Release(ctx, name, holder, token)
}

func TestRunStepsDownBeforeTheLeaseCanPassOn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		mem := lease.NewMemStore()
		s := &flaky{Store: mem, holder: "a"}
		var steppedDown, bTookOver time.Time

		ctx, stop := context.WithCancel(t.Context())
		defer stop()
		var wg sync.WaitGroup
		wg.Go(func() {
			_ = lease.Run(ctx, s, "relay", "a", ttl, func(ctx context.Context, _ uint64) {
				<-ctx.Done()
				steppedDown = time.Now()
			})
		})
		time.Sleep(time.Second)
		synctest.Wait()

		s.broken.Store(true) // a can't reach the store to renew
		start := time.Now()
		for {
			if _, err := mem.Acquire(ctx, "relay", "b", ttl); err == nil {
				bTookOver = time.Now()
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		stop()
		wg.Wait()

		if steppedDown.IsZero() || !steppedDown.Before(bTookOver) {
			t.Fatalf("a stepped down at %v, b took over at %v: a must stop first",
				steppedDown.Sub(start), bTookOver.Sub(start))
		}
	})
}

func holderOf(l *leaders) string {
	latest, who := uint64(0), ""
	l.tokens.Range(func(k, v any) bool {
		if ts := v.([]uint64); len(ts) > 0 && ts[len(ts)-1] > latest {
			latest, who = ts[len(ts)-1], k.(string)
		}
		return true
	})
	return who
}

func lastToken(l *leaders, holder string) uint64 {
	v, _ := l.tokens.Load(holder)
	ts := v.([]uint64)
	return ts[len(ts)-1]
}
