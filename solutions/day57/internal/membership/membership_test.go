package membership_test

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"example.com/payd/internal/membership"
)

const interval = 100 * time.Millisecond

// net delivers gossip after 1ms unless the link is cut or a node is down.
type net struct {
	mu    sync.Mutex
	nodes map[string]*membership.Node
	stop  map[string]context.CancelFunc
	down  map[string]bool
	cut   map[[2]string]bool
	wg    sync.WaitGroup
	ids   []string
	seeds []string
}

func (nw *net) Send(g membership.Gossip) {
	time.AfterFunc(time.Millisecond, func() {
		nw.mu.Lock()
		blocked := nw.down[g.From] || nw.down[g.To] || nw.cut[[2]string{g.From, g.To}]
		n := nw.nodes[g.To]
		nw.mu.Unlock()
		if !blocked && n != nil {
			n.Deliver(g)
		}
	})
}

func newNet(t *testing.T, size int) *net {
	nw := &net{nodes: map[string]*membership.Node{}, stop: map[string]context.CancelFunc{},
		down: map[string]bool{}, cut: map[[2]string]bool{}, seeds: []string{"payd-1"}}
	for i := 1; i <= size; i++ {
		nw.ids = append(nw.ids, fmt.Sprint("payd-", i))
	}
	for _, id := range nw.ids {
		nw.start(id)
	}
	t.Cleanup(func() {
		for _, id := range nw.ids {
			nw.crash(id)
		}
		nw.wg.Wait()
		time.Sleep(10 * time.Millisecond)
	})
	return nw
}

func (nw *net) start(id string) {
	n := membership.New(membership.Config{ID: id, Seeds: nw.seeds, Transport: nw, Interval: interval, Seed: 1})
	ctx, cancel := context.WithCancel(context.Background())
	nw.mu.Lock()
	nw.nodes[id], nw.stop[id], nw.down[id] = n, cancel, false
	nw.mu.Unlock()
	nw.wg.Go(func() { _ = n.Run(ctx) })
}

func (nw *net) crash(id string) {
	nw.mu.Lock()
	nw.down[id] = true
	stop := nw.stop[id]
	nw.mu.Unlock()
	stop()
}

func (nw *net) node(id string) *membership.Node {
	nw.mu.Lock()
	defer nw.mu.Unlock()
	return nw.nodes[id]
}

func (nw *net) isolate(id string) {
	nw.mu.Lock()
	defer nw.mu.Unlock()
	for _, o := range nw.ids {
		nw.cut[[2]string{id, o}] = true
		nw.cut[[2]string{o, id}] = true
	}
}

func (nw *net) heal() {
	nw.mu.Lock()
	nw.cut = map[[2]string]bool{}
	nw.mu.Unlock()
}

// stateOf returns what observer believes about id.
func (nw *net) stateOf(observer, id string) (membership.State, bool) {
	for _, m := range nw.node(observer).Members() {
		if m.ID == id {
			return m.State, true
		}
	}
	return 0, false
}

func (nw *net) everyoneSees(t *testing.T, id string, want membership.State, except ...string) {
	t.Helper()
	for _, o := range nw.ids {
		if o == id || slices.Contains(except, o) {
			continue
		}
		if got, ok := nw.stateOf(o, id); !ok || got != want {
			t.Fatalf("%s sees %s as %v (known %v), want %v", o, id, got, ok, want)
		}
	}
}

func TestMembershipEveryoneFindsEveryone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		nw := newNet(t, 6)
		time.Sleep(2 * time.Second) // 20 rounds
		for _, id := range nw.ids {
			if got := nw.node(id).Alive(); !slices.Equal(got, nw.ids) {
				t.Fatalf("%s knows %v as alive, want all of %v", id, got, nw.ids)
			}
		}
	})
}

func TestMembershipCrashIsSuspectedThenDead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		nw := newNet(t, 5)
		time.Sleep(2 * time.Second)
		nw.crash("payd-3")

		time.Sleep(10*interval + 2*interval) // past SuspectAfter
		nw.everyoneSees(t, "payd-3", membership.Suspect, "payd-3")
		time.Sleep(20 * interval) // past DeadAfter
		nw.everyoneSees(t, "payd-3", membership.Dead, "payd-3")
		for _, id := range nw.ids {
			if id != "payd-3" && slices.Contains(nw.node(id).Alive(), "payd-3") {
				t.Fatalf("%s still lists payd-3 as alive", id)
			}
		}
	})
}

func TestMembershipLiveNodesAreNeverSuspected(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		nw := newNet(t, 8)
		for range 100 { // 10s, sampled every round
			time.Sleep(interval)
			for _, o := range nw.ids {
				for _, m := range nw.node(o).Members() {
					if m.State != membership.Alive {
						t.Fatalf("%s marked %s %v with nothing wrong", o, m.ID, m.State)
					}
				}
			}
		}
	})
}

func TestMembershipRestartedNodeRejoins(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		nw := newNet(t, 4)
		time.Sleep(time.Second)
		nw.crash("payd-2")
		time.Sleep(5 * time.Second)
		nw.everyoneSees(t, "payd-2", membership.Dead, "payd-2")

		nw.start("payd-2") // heartbeat restarts at 0, in a new incarnation
		time.Sleep(2 * time.Second)
		nw.everyoneSees(t, "payd-2", membership.Alive)
	})
}

func TestMembershipPartitionedNodeComesBack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		nw := newNet(t, 5)
		time.Sleep(time.Second)
		nw.isolate("payd-5")
		time.Sleep(5 * time.Second)
		nw.everyoneSees(t, "payd-5", membership.Dead, "payd-5")
		if got := nw.node("payd-5").Alive(); !slices.Equal(got, []string{"payd-5"}) {
			t.Fatalf("cut off, payd-5 thinks %v are alive", got)
		}

		nw.heal()
		time.Sleep(2 * time.Second)
		nw.everyoneSees(t, "payd-5", membership.Alive)
		if got := nw.node("payd-5").Alive(); !slices.Equal(got, nw.ids) {
			t.Fatalf("after healing payd-5 sees %v", got)
		}
	})
}

func TestBeatOrdersByIncarnationFirst(t *testing.T) {
	old := membership.Beat{Incarnation: 1, Heartbeat: 900}
	restarted := membership.Beat{Incarnation: 2, Heartbeat: 1}
	if old.Compare(restarted) >= 0 {
		t.Fatal("a new incarnation beats any heartbeat of the old one")
	}
	if (membership.Beat{Incarnation: 2, Heartbeat: 2}).Compare(restarted) <= 0 {
		t.Fatal("within an incarnation the heartbeat decides")
	}
}
