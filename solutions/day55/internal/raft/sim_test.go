package raft_test

// A simulated network and cluster for running Raft inside a synctest
// bubble. Messages take 1ms of fake time; links can be cut in either
// direction and nodes can crash and restart with their storage intact.

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"example.com/payd/internal/raft"
)

const latency = time.Millisecond

type network struct {
	mu    sync.Mutex
	nodes map[int]*raft.Node
	cut   map[[2]int]bool
	down  map[int]bool
}

// Send delivers m after the network's latency, unless the link is cut or
// either end is down when it would arrive.
func (nw *network) Send(m raft.Message) {
	time.AfterFunc(latency, func() {
		nw.mu.Lock()
		blocked := nw.down[m.From] || nw.down[m.To] || nw.cut[[2]int{m.From, m.To}]
		n := nw.nodes[m.To]
		nw.mu.Unlock()
		if !blocked && n != nil {
			n.Deliver(m)
		}
	})
}

type cluster struct {
	t      *testing.T
	ids    []int
	nw     *network
	stores map[int]*raft.MemStorage

	mu      sync.Mutex
	applied map[int][]string // commands each node applied, no-ops left out
	stop    map[int]context.CancelFunc
	wg      sync.WaitGroup
}

func newCluster(t *testing.T, size int) *cluster {
	c := &cluster{
		t:       t,
		nw:      &network{nodes: map[int]*raft.Node{}, cut: map[[2]int]bool{}, down: map[int]bool{}},
		stores:  map[int]*raft.MemStorage{},
		applied: map[int][]string{},
		stop:    map[int]context.CancelFunc{},
	}
	for id := 1; id <= size; id++ {
		c.ids = append(c.ids, id)
		c.stores[id] = &raft.MemStorage{}
	}
	for _, id := range c.ids {
		c.start(id)
	}
	t.Cleanup(c.shutdown)
	return c
}

// start runs node id from its storage, as a fresh process would.
func (c *cluster) start(id int) {
	n := raft.New(raft.Config{
		ID: id, Peers: c.ids, Transport: c.nw, Storage: c.stores[id],
		Seed: 42,
		Apply: func(e raft.Entry) {
			if e.Command == nil {
				return
			}
			c.mu.Lock()
			c.applied[id] = append(c.applied[id], string(e.Command))
			c.mu.Unlock()
		},
	})
	ctx, cancel := context.WithCancel(context.Background())
	c.mu.Lock()
	c.applied[id] = nil // the state machine starts empty and replays the log
	c.stop[id] = cancel
	c.mu.Unlock()
	c.nw.mu.Lock()
	c.nw.nodes[id] = n
	c.nw.down[id] = false
	c.nw.mu.Unlock()
	c.wg.Go(func() { _ = n.Run(ctx) })
}

// crash stops node id at once; its storage keeps what it saved.
func (c *cluster) crash(id int) {
	c.nw.mu.Lock()
	c.nw.down[id] = true
	c.nw.mu.Unlock()
	c.mu.Lock()
	stop := c.stop[id]
	c.mu.Unlock()
	stop()
}

func (c *cluster) node(id int) *raft.Node {
	c.nw.mu.Lock()
	defer c.nw.mu.Unlock()
	return c.nw.nodes[id]
}

func (c *cluster) isDown(id int) bool {
	c.nw.mu.Lock()
	defer c.nw.mu.Unlock()
	return c.nw.down[id]
}

// partition cuts every link between nodes in different groups.
func (c *cluster) partition(groups ...[]int) {
	c.nw.mu.Lock()
	defer c.nw.mu.Unlock()
	c.nw.cut = map[[2]int]bool{}
	for i, g := range groups {
		for j, h := range groups {
			if i == j {
				continue
			}
			for _, a := range g {
				for _, b := range h {
					c.nw.cut[[2]int{a, b}] = true
				}
			}
		}
	}
}

func (c *cluster) heal() { c.partition() }

// leaders returns the running nodes that believe they lead.
func (c *cluster) leaders(among []int) []int {
	var out []int
	for _, id := range among {
		if !c.isDown(id) && c.node(id).Status().Role == raft.Leader {
			out = append(out, id)
		}
	}
	return out
}

// waitLeader waits up to 5s of fake time for exactly one leader among the
// given nodes and returns it.
func (c *cluster) waitLeader(among ...int) int {
	c.t.Helper()
	if len(among) == 0 {
		among = c.ids
	}
	for range 500 {
		if l := c.leaders(among); len(l) == 1 {
			return l[0]
		}
		time.Sleep(10 * time.Millisecond)
	}
	c.t.Fatalf("no single leader among %v after 5s: %v", among, c.leaders(among))
	return 0
}

// propose submits cmd to the leader among the given nodes.
func (c *cluster) propose(cmd string, among ...int) uint64 {
	c.t.Helper()
	l := c.waitLeader(among...)
	idx, err := c.node(l).Propose(context.Background(), []byte(cmd))
	if err != nil {
		c.t.Fatalf("propose %q to leader %d: %v", cmd, l, err)
	}
	return idx
}

func (c *cluster) appliedBy(id int) []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.applied[id])
}

// waitApplied waits up to 5s for each listed node to have applied want.
func (c *cluster) waitApplied(want []string, nodes ...int) {
	c.t.Helper()
	for range 500 {
		done := true
		for _, id := range nodes {
			if !slices.Equal(c.appliedBy(id), want) {
				done = false
			}
		}
		if done {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	for _, id := range nodes {
		c.t.Errorf("node %d applied %v", id, c.appliedBy(id))
	}
	c.t.Fatalf("want every node in %v to apply %v", nodes, want)
}

// checkPrefixes fails if two nodes applied different commands at the same
// position: Raft's state machine safety property.
func (c *cluster) checkPrefixes() {
	c.t.Helper()
	for _, a := range c.ids {
		for _, b := range c.ids {
			x, y := c.appliedBy(a), c.appliedBy(b)
			k := min(len(x), len(y))
			if !slices.Equal(x[:k], y[:k]) {
				c.t.Fatalf("nodes %d and %d disagree:\n%d: %v\n%d: %v", a, b, a, x, b, y)
			}
		}
	}
}

func (c *cluster) shutdown() {
	for _, id := range c.ids {
		if !c.isDown(id) {
			c.crash(id)
		}
	}
	c.wg.Wait()
	time.Sleep(10 * latency) // let messages in flight land on closed nodes
}

func cmds(prefix string, n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("%s%d", prefix, i+1)
	}
	return out
}
