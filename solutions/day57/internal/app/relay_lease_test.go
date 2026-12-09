package app_test

import (
	"context"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"example.com/payd/internal/app"
	"example.com/payd/internal/broker"
	"example.com/payd/internal/lease"
	"example.com/payd/internal/outbox"
)

// drainLog records which replica's relay drained the shared outbox.
type drainLog struct {
	mu    sync.Mutex
	count map[string]int
}

func (d *drainLog) add(who string) { d.mu.Lock(); d.count[who]++; d.mu.Unlock() }

func (d *drainLog) reset() map[string]int {
	d.mu.Lock()
	defer d.mu.Unlock()
	c := d.count
	d.count = map[string]int{}
	return c
}

// taggedStore is one replica's view of the shared outbox.
type taggedStore struct {
	outbox.Store
	who string
	log *drainLog
}

func (s *taggedStore) Drain(ctx context.Context, limit int, fn func(context.Context, []outbox.Message) error) (int, error) {
	s.log.add(s.who)
	return s.Store.Drain(ctx, limit, fn)
}

func TestOnlyTheLeaseHolderRunsTheRelay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		shared := outbox.NewMemStore()
		brk := broker.New(broker.Config{Partitions: 1, Capacity: 64, AckTimeout: -1})
		leases := lease.NewMemStore()
		drains := &drainLog{count: map[string]int{}}

		stops := map[string]context.CancelFunc{}
		var wg sync.WaitGroup
		for _, id := range []string{"payd-0", "payd-1", "payd-2"} {
			relay := outbox.NewRelay(&taggedStore{Store: shared, who: id, log: drains}, brk, nil)
			a, err := app.New(app.Config{
				Relay:           relay,
				RelayLease:      leases,
				ReplicaID:       id,
				RelayLeaseTTL:   3 * time.Second,
				ShutdownTimeout: time.Second,
			})
			if err != nil {
				t.Fatal(err)
			}
			ctx, stop := context.WithCancel(t.Context())
			stops[id] = stop
			wg.Go(func() { _ = a.Serve(ctx) })
		}

		time.Sleep(10 * time.Second)
		drains.reset()
		time.Sleep(10 * time.Second)
		got := drains.reset()
		if len(got) != 1 {
			t.Fatalf("replicas that drained the outbox: %v, want exactly one", got)
		}
		var leader string
		for id := range got {
			leader = id
		}

		stops[leader]()
		time.Sleep(10 * time.Second) // the lease is released on shutdown
		drains.reset()
		time.Sleep(10 * time.Second)
		got = drains.reset()
		if _, ok := got[leader]; ok || len(got) != 1 {
			t.Fatalf("after %s stopped, drains came from %v; want exactly one other replica", leader, got)
		}

		for _, stop := range stops {
			stop()
		}
		wg.Wait()
	})
}
