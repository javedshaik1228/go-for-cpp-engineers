package hlc_test

import (
	"errors"
	"sync"
	"testing"
	"time"

	"example.com/payd/internal/hlc"
)

// fakeWall is a wall clock the test moves by hand, backwards included.
type fakeWall struct {
	mu sync.Mutex
	ns int64
}

func (f *fakeWall) now() int64   { f.mu.Lock(); defer f.mu.Unlock(); return f.ns }
func (f *fakeWall) set(ns int64) { f.mu.Lock(); f.ns = ns; f.mu.Unlock() }

func TestLamportWitnessJumpsPastTheSender(t *testing.T) {
	var a, b hlc.Lamport
	a.Tick()
	a.Tick()
	sent := a.Tick() // 3
	if got := b.Witness(sent); got != 4 {
		t.Fatalf("receive after a send at 3 = %d, want 4", got)
	}
	if got := b.Tick(); got != 5 {
		t.Fatalf("next local event = %d, want 5", got)
	}
	if got := a.Witness(1); got != 4 {
		t.Fatalf("an old message must not move the clock back: got %d, want 4", got)
	}
}

func TestLamportIsSafeForConcurrentUse(t *testing.T) {
	var l hlc.Lamport
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 1000 {
				l.Tick()
			}
		})
	}
	wg.Wait()
	if got := l.Tick(); got != 8001 {
		t.Fatalf("after 8000 ticks the next is %d, want 8001", got)
	}
}

func TestHLCNowFollowsTheWallClock(t *testing.T) {
	w := &fakeWall{ns: 1000}
	c := hlc.New(w.now, 0)
	if got := c.Now(); got != (hlc.Timestamp{Wall: 1000}) {
		t.Fatalf("Now = %+v, want {1000 0}", got)
	}
	w.set(2000)
	if got := c.Now(); got != (hlc.Timestamp{Wall: 2000}) {
		t.Fatalf("Now after the wall moved = %+v, want {2000 0}", got)
	}
}

func TestHLCNowNeverGoesBackwards(t *testing.T) {
	w := &fakeWall{ns: 5000}
	c := hlc.New(w.now, 0)
	first := c.Now()
	w.set(4000) // NTP stepped the clock back
	second := c.Now()
	third := c.Now()
	if !first.Less(second) || !second.Less(third) {
		t.Fatalf("readings %v, %v, %v are not strictly increasing", first, second, third)
	}
	if second.Wall != 5000 || second.Logical != 1 {
		t.Fatalf("after the step back Now = %+v, want {5000 1}", second)
	}
}

func TestHLCUpdateOrdersAReceiveAfterTheSend(t *testing.T) {
	// Replica A's clock runs 300ns ahead of B's. A message A sends must
	// still be stamped before B's receive.
	wa, wb := &fakeWall{ns: 10_300}, &fakeWall{ns: 10_000}
	a, b := hlc.New(wa.now, time.Second), hlc.New(wb.now, time.Second)

	sent := a.Now()
	recv, err := b.Update(sent)
	if err != nil {
		t.Fatal(err)
	}
	if !sent.Less(recv) {
		t.Fatalf("receive %v is not after send %v", recv, sent)
	}
	if recv != (hlc.Timestamp{Wall: 10_300, Logical: 1}) {
		t.Fatalf("receive = %+v, want {10300 1}", recv)
	}
	if next := b.Now(); !recv.Less(next) {
		t.Fatalf("B's next event %v is not after its receive %v", next, recv)
	}
}

func TestHLCUpdateWithEqualWallsTakesTheLargerCounter(t *testing.T) {
	w := &fakeWall{ns: 100}
	c := hlc.New(w.now, 0)
	c.Now() // {100 0}
	got, err := c.Update(hlc.Timestamp{Wall: 100, Logical: 7})
	if err != nil {
		t.Fatal(err)
	}
	if got != (hlc.Timestamp{Wall: 100, Logical: 8}) {
		t.Fatalf("Update = %+v, want {100 8}", got)
	}
}

func TestHLCUpdateIgnoresAnOldTimestamp(t *testing.T) {
	w := &fakeWall{ns: 9000}
	c := hlc.New(w.now, 0)
	got, err := c.Update(hlc.Timestamp{Wall: 10, Logical: 99})
	if err != nil {
		t.Fatal(err)
	}
	if got != (hlc.Timestamp{Wall: 9000}) {
		t.Fatalf("Update with an old remote = %+v, want {9000 0}", got)
	}
}

func TestHLCRejectsARemoteClockTooFarAhead(t *testing.T) {
	w := &fakeWall{ns: 0}
	c := hlc.New(w.now, 500*time.Millisecond)
	before := c.Now()
	_, err := c.Update(hlc.Timestamp{Wall: int64(time.Hour)})
	if !errors.Is(err, hlc.ErrClockSkew) {
		t.Fatalf("err = %v, want ErrClockSkew", err)
	}
	if after := c.Now(); after.Wall != before.Wall {
		t.Fatalf("a rejected update moved the clock to %v", after)
	}
	if _, err := c.Update(hlc.Timestamp{Wall: int64(400 * time.Millisecond)}); err != nil {
		t.Fatalf("400ms ahead is inside the 500ms bound: %v", err)
	}
}

func TestHLCCompare(t *testing.T) {
	a := hlc.Timestamp{Wall: 1, Logical: 5}
	b := hlc.Timestamp{Wall: 2}
	c := hlc.Timestamp{Wall: 2, Logical: 1}
	if a.Compare(b) != -1 || b.Compare(a) != 1 || b.Compare(c) != -1 || c.Compare(c) != 0 {
		t.Fatal("Compare orders by Wall, then Logical")
	}
	if !(hlc.Timestamp{}).IsZero() || a.IsZero() {
		t.Fatal("IsZero")
	}
}

func TestHLCIsSafeForConcurrentUse(t *testing.T) {
	c := hlc.New(nil, 0)
	var mu sync.Mutex
	seen := map[hlc.Timestamp]bool{}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 500 {
				ts := c.Now()
				mu.Lock()
				if seen[ts] {
					t.Errorf("timestamp %v handed out twice", ts)
				}
				seen[ts] = true
				mu.Unlock()
			}
		})
	}
	wg.Wait()
}
