package shard_test

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"sync"
	"testing"

	"example.com/payd/internal/shard"
)

func merchants(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = "m_" + strconv.Itoa(i)
	}
	return out
}

func TestRingEmptyAndSingleNode(t *testing.T) {
	r := shard.NewRing(64)
	if got := r.Owner("m_1"); got != "" {
		t.Fatalf("an empty ring has no owner, got %q", got)
	}
	r.Add("payd-0")
	r.Add("payd-0") // twice is harmless
	for _, k := range merchants(100) {
		if got := r.Owner(k); got != "payd-0" {
			t.Fatalf("with one node, %s belongs to %q", k, got)
		}
	}
	if got := r.Nodes(); !slices.Equal(got, []string{"payd-0"}) {
		t.Fatalf("Nodes = %v", got)
	}
}

func TestRingIsDeterministic(t *testing.T) {
	a, b := shard.NewRing(64), shard.NewRing(64)
	for _, n := range []string{"payd-0", "payd-1", "payd-2"} {
		a.Add(n)
	}
	for _, n := range []string{"payd-2", "payd-0", "payd-1"} { // another order
		b.Add(n)
	}
	for _, k := range merchants(1000) {
		if a.Owner(k) != b.Owner(k) {
			t.Fatalf("two replicas disagree about %s: every replica must build the same ring", k)
		}
	}
}

func TestRingSpreadsKeysEvenly(t *testing.T) {
	r := shard.NewRing(128)
	nodes := []string{"payd-0", "payd-1", "payd-2", "payd-3", "payd-4"}
	for _, n := range nodes {
		r.Add(n)
	}
	count := map[string]int{}
	keys := merchants(20000)
	for _, k := range keys {
		count[r.Owner(k)]++
	}
	fair := float64(len(keys)) / float64(len(nodes))
	for _, n := range nodes {
		if dev := math.Abs(float64(count[n])-fair) / fair; dev > 0.2 {
			t.Errorf("%s owns %d keys, %.0f%% off the fair share %.0f", n, count[n], dev*100, fair)
		}
	}
}

func TestAddingANodeMovesOnlyItsShare(t *testing.T) {
	r := shard.NewRing(128)
	for _, n := range []string{"payd-0", "payd-1", "payd-2", "payd-3"} {
		r.Add(n)
	}
	keys := merchants(20000)
	before := map[string]string{}
	for _, k := range keys {
		before[k] = r.Owner(k)
	}

	r.Add("payd-4")
	moved := 0
	for _, k := range keys {
		now := r.Owner(k)
		if now == before[k] {
			continue
		}
		moved++
		if now != "payd-4" {
			t.Fatalf("%s moved from %s to %s: keys may only move to the new node", k, before[k], now)
		}
	}
	if share := float64(moved) / float64(len(keys)); share < 0.12 || share > 0.28 {
		t.Errorf("%.0f%% of keys moved, want about 20%% (1/5)", share*100)
	}

	r.Remove("payd-4")
	for _, k := range keys {
		if r.Owner(k) != before[k] {
			t.Fatalf("removing the new node should give %s back to %s", k, before[k])
		}
	}
}

func TestOwnersAreDistinctAndStartWithTheOwner(t *testing.T) {
	r := shard.NewRing(64)
	for _, n := range []string{"payd-0", "payd-1", "payd-2"} {
		r.Add(n)
	}
	for _, k := range merchants(200) {
		got := r.Owners(k, 3)
		if len(got) != 3 || got[0] != r.Owner(k) {
			t.Fatalf("Owners(%s, 3) = %v, want 3 starting with %s", k, got, r.Owner(k))
		}
		s := slices.Clone(got)
		slices.Sort(s)
		if len(slices.Compact(s)) != 3 {
			t.Fatalf("Owners(%s, 3) = %v repeats a node", k, got)
		}
	}
	if got := r.Owners("m_1", 10); len(got) != 3 {
		t.Fatalf("asking for more owners than nodes gives every node once: %v", got)
	}
}

func TestMoveCutoverNeedsACopy(t *testing.T) {
	m := shard.NewMove(shard.NewMemStore(), shard.NewMemStore())
	if err := m.Cutover(); !errors.Is(err, shard.ErrNotCopied) {
		t.Fatalf("Cutover before Copy: err = %v, want ErrNotCopied", err)
	}
	if m.Phase() != shard.Serving {
		t.Fatalf("phase = %v, want serving", m.Phase())
	}
}

func TestMoveCopiesExistingKeysThenCutsOver(t *testing.T) {
	from, to := shard.NewMemStore(), shard.NewMemStore()
	m := shard.NewMove(from, to)
	for i := range 50 {
		m.Put(fmt.Sprint("m_", i), "v1")
	}
	if _, ok := to.Get("m_1"); ok {
		t.Fatal("before the copy, writes must only reach the old node")
	}
	n, err := m.Copy(t.Context())
	if err != nil || n != 50 {
		t.Fatalf("Copy = %d, %v; want 50 keys", n, err)
	}
	if m.Phase() != shard.Copying {
		t.Fatalf("phase = %v, want copying", m.Phase())
	}
	m.Put("m_1", "v2")
	if v, _ := to.Get("m_1"); v != "v2" {
		t.Fatal("while copying, writes must reach the new node too")
	}
	if err := m.Cutover(); err != nil {
		t.Fatal(err)
	}
	m.Put("m_2", "v3")
	if v, _ := from.Get("m_2"); v != "v1" {
		t.Fatal("after cutover, writes go to the new node only")
	}
	if v, _ := m.Get("m_2"); v != "v3" {
		t.Fatalf("after cutover reads come from the new node, got %q", v)
	}
}

func TestMoveCopyStopsWithTheContext(t *testing.T) {
	from := shard.NewMemStore()
	for i := range 10 {
		from.Put(fmt.Sprint("m_", i), "v")
	}
	m := shard.NewMove(from, shard.NewMemStore())
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := m.Copy(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if err := m.Cutover(); !errors.Is(err, shard.ErrNotCopied) {
		t.Fatal("an interrupted copy must not allow a cutover")
	}
	if n, err := m.Copy(t.Context()); err != nil || n != 10 {
		t.Fatalf("a second Copy = %d, %v; want all 10 keys", n, err)
	}
}

func TestMoveUnderConcurrentWritesLosesNothing(t *testing.T) {
	from, to := shard.NewMemStore(), shard.NewMemStore()
	m := shard.NewMove(from, to)
	keys := merchants(200)
	for _, k := range keys {
		m.Put(k, "0")
	}

	// Each writer owns some keys and writes 1, 2, 3, ... to them while the
	// copy runs; readers read throughout.
	const writers, rounds = 4, 200
	var wg sync.WaitGroup
	start := make(chan struct{})
	for w := range writers {
		wg.Go(func() {
			<-start
			for i := 1; i <= rounds; i++ {
				for j := w; j < len(keys); j += writers {
					m.Put(keys[j], strconv.Itoa(i))
				}
			}
		})
	}
	wg.Go(func() {
		<-start
		for range rounds {
			for _, k := range keys {
				if _, ok := m.Get(k); !ok {
					t.Errorf("read of %s found nothing mid-move", k)
					return
				}
			}
		}
	})
	close(start)
	if _, err := m.Copy(t.Context()); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	if err := m.Cutover(); err != nil {
		t.Fatal(err)
	}
	for _, k := range keys {
		if v, _ := m.Get(k); v != strconv.Itoa(rounds) {
			t.Fatalf("after the move %s = %q, want the last write %d", k, v, rounds)
		}
	}
}
