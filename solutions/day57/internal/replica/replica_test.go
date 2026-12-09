package replica_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"example.com/payd/internal/replica"
)

func TestPrimaryNumbersWritesInOrder(t *testing.T) {
	p := replica.NewPrimary()
	if got := p.Put("pay_1", "pending"); got != 1 {
		t.Fatalf("first LSN = %d, want 1", got)
	}
	if got := p.Put("pay_1", "captured"); got != 2 {
		t.Fatalf("second LSN = %d, want 2", got)
	}
	if v, _ := p.Get("pay_1"); v != "captured" {
		t.Fatalf("primary reads %q, want captured", v)
	}
	ch := p.Since(1)
	if len(ch) != 1 || ch[0] != (replica.Change{LSN: 2, Key: "pay_1", Value: "captured"}) {
		t.Fatalf("Since(1) = %+v", ch)
	}
	if p.Since(2) != nil {
		t.Fatal("Since(last) should be empty")
	}
	ch[0].Value = "mutated"
	if again := p.Since(1); again[0].Value != "captured" {
		t.Fatal("Since must return a copy of the log")
	}
}

func TestReplicaAppliesInOrderAndSkipsReplays(t *testing.T) {
	p, r := replica.NewPrimary(), replica.NewReplica()
	p.Put("a", "1")
	p.Put("b", "2")
	if err := r.Apply(p.Since(0)); err != nil {
		t.Fatal(err)
	}
	if err := r.Apply(p.Since(0)); err != nil { // the same batch again
		t.Fatalf("replaying a batch must be harmless: %v", err)
	}
	if r.Applied() != 2 {
		t.Fatalf("Applied = %d, want 2", r.Applied())
	}
	if v, ok := r.Get("b"); !ok || v != "2" {
		t.Fatalf("replica reads b = %q, %v", v, ok)
	}
}

func TestReplicaRefusesAGap(t *testing.T) {
	r := replica.NewReplica()
	err := r.Apply([]replica.Change{{LSN: 1, Key: "a", Value: "1"}, {LSN: 3, Key: "c", Value: "3"}})
	if !errors.Is(err, replica.ErrGap) {
		t.Fatalf("err = %v, want ErrGap", err)
	}
	if r.Applied() != 1 {
		t.Fatalf("Applied = %d: the change before the gap should stay applied", r.Applied())
	}
	if _, ok := r.Get("c"); ok {
		t.Fatal("the change after the gap must not be applied")
	}
}

func TestReadYourWritesUsesThePrimaryUntilTheReplicaCatchesUp(t *testing.T) {
	p, r := replica.NewPrimary(), replica.NewReplica()
	rt := &replica.Router{Primary: p, Replica: r}

	p.Put("pay_1", "pending")
	mustApply(t, r, p.Since(0))
	token := p.Put("pay_1", "captured") // not replicated yet

	if v, _, src := rt.Get("pay_1", 0); v != "pending" || src != replica.FromReplica {
		t.Fatalf("a reader without a token gets the replica's stale %q from %v, want pending from replica", v, src)
	}
	if v, _, src := rt.Get("pay_1", token); v != "captured" || src != replica.FromPrimary {
		t.Fatalf("the writer reads %q from %v, want captured from primary", v, src)
	}

	mustApply(t, r, p.Since(r.Applied()))
	if v, _, src := rt.Get("pay_1", token); v != "captured" || src != replica.FromReplica {
		t.Fatalf("after catch-up the writer reads %q from %v, want captured from replica", v, src)
	}
}

func TestFollowShipsChangesEveryInterval(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, r := replica.NewPrimary(), replica.NewReplica()
		ctx, cancel := context.WithCancel(t.Context())
		var wg sync.WaitGroup
		var err error
		wg.Go(func() { err = replica.Follow(ctx, p, r, 100*time.Millisecond) })

		p.Put("a", "1")
		time.Sleep(50 * time.Millisecond)
		synctest.Wait()
		if r.Applied() != 0 {
			t.Fatal("the change arrived before the first interval")
		}
		time.Sleep(50 * time.Millisecond)
		synctest.Wait()
		if r.Applied() != 1 {
			t.Fatalf("after one interval Applied = %d, want 1", r.Applied())
		}
		cancel()
		wg.Wait()
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Follow returned %v, want context.Canceled", err)
		}
	})
}

func TestReplicaIsSafeForConcurrentUse(t *testing.T) {
	p, r := replica.NewPrimary(), replica.NewReplica()
	rt := &replica.Router{Primary: p, Replica: r}
	var wg sync.WaitGroup
	wg.Go(func() {
		for range 500 {
			p.Put("k", "v")
		}
	})
	wg.Go(func() {
		for range 500 {
			_ = r.Apply(p.Since(r.Applied()))
		}
	})
	wg.Go(func() {
		for range 500 {
			rt.Get("k", r.Applied())
		}
	})
	wg.Wait()
}

func mustApply(t *testing.T, r *replica.Replica, changes []replica.Change) {
	t.Helper()
	if err := r.Apply(changes); err != nil {
		t.Fatal(err)
	}
}
