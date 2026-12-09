// Package membership lets payd replicas find each other and notice when one
// fails, with no central registry: gossip-style failure detection (van
// Renesse et al., 1998), the scheme Cassandra uses.
//
// Each replica keeps a table of members and a heartbeat counter of its
// own. Every interval it bumps its heartbeat and sends its table to a few
// random members, which merge it: for each member, the larger heartbeat
// wins. A heartbeat that hasn't grown for SuspectAfter marks its member
// suspect, and for DeadAfter, dead. News spreads like an epidemic: every
// replica hears of a change within O(log N) rounds, and no single message
// loss matters.
//
// A restarted replica starts its heartbeat from zero, which its peers would
// ignore as old news. So each run also has an incarnation, the time it
// started, compared before the heartbeat.
package membership

import (
	"cmp"
	"context"
	"math/rand/v2"
	"slices"
	"sync"
	"time"
)

// State is what this replica believes about a member.
type State int

const (
	Alive State = iota
	Suspect
	Dead
)

func (s State) String() string { return [...]string{"alive", "suspect", "dead"}[s] }

// Beat is a member's liveness counter: Incarnation (when it started), then
// Heartbeat within that run.
type Beat struct {
	Incarnation int64
	Heartbeat   uint64
}

// Compare orders beats, older first.
func (b Beat) Compare(c Beat) int {
	return cmp.Or(cmp.Compare(b.Incarnation, c.Incarnation), cmp.Compare(b.Heartbeat, c.Heartbeat))
}

// Gossip is the message replicas exchange: the sender's view of every
// member it believes is not dead.
type Gossip struct {
	From    string
	To      string
	Members map[string]Beat
}

// Transport sends gossip. Send must not block.
type Transport interface {
	Send(g Gossip)
}

// Member is one row of the table.
type Member struct {
	ID    string
	Beat  Beat
	State State
	Seen  time.Time // when Beat last grew, on this replica's clock
}

// Config sets up a Node.
type Config struct {
	ID           string
	Seeds        []string // members to contact before any others are known
	Transport    Transport
	Interval     time.Duration // default 100ms
	Fanout       int           // members gossiped to per interval; default 2
	SuspectAfter time.Duration // default 10 intervals
	DeadAfter    time.Duration // default 30 intervals
	Seed         uint64        // for choosing gossip targets
}

// Node is one replica's view of the membership.
type Node struct {
	cfg   Config
	rng   *rand.Rand
	inbox chan Gossip

	mu      sync.Mutex
	members map[string]*Member
}

// New returns a node that knows only itself.
func New(cfg Config) *Node {
	if cfg.Interval <= 0 {
		cfg.Interval = 100 * time.Millisecond
	}
	if cfg.Fanout <= 0 {
		cfg.Fanout = 2
	}
	if cfg.SuspectAfter <= 0 {
		cfg.SuspectAfter = 10 * cfg.Interval
	}
	if cfg.DeadAfter <= 0 {
		cfg.DeadAfter = 30 * cfg.Interval
	}
	n := &Node{
		cfg:     cfg,
		rng:     rand.New(rand.NewPCG(cfg.Seed, uint64(len(cfg.ID)))),
		inbox:   make(chan Gossip, 256),
		members: map[string]*Member{},
	}
	n.members[cfg.ID] = &Member{ID: cfg.ID, Beat: Beat{Incarnation: time.Now().UnixNano()}, Seen: time.Now()}
	return n
}

// Deliver hands the node gossip from the network. It never blocks.
func (n *Node) Deliver(g Gossip) {
	select {
	case n.inbox <- g:
	default: // gossip is redundant; dropping one costs nothing
	}
}

// Run gossips every interval until ctx is done.
func (n *Node) Run(ctx context.Context) error {
	t := time.NewTicker(n.cfg.Interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case g := <-n.inbox:
			n.merge(g)
		case <-t.C:
			n.round()
		}
	}
}

// merge takes every beat newer than the one on record.
func (n *Node) merge(g Gossip) {
	n.mu.Lock()
	defer n.mu.Unlock()
	now := time.Now()
	for id, b := range g.Members {
		if id == n.cfg.ID {
			continue // nobody knows better than us whether we're alive
		}
		m, ok := n.members[id]
		if !ok {
			n.members[id] = &Member{ID: id, Beat: b, Seen: now}
			continue
		}
		if m.Beat.Compare(b) < 0 {
			m.Beat, m.Seen, m.State = b, now, Alive
		}
	}
}

// round bumps our heartbeat, updates suspicion and gossips to a few members.
func (n *Node) round() {
	n.mu.Lock()
	now := time.Now()
	self := n.members[n.cfg.ID]
	self.Beat.Heartbeat++
	self.Seen = now

	digest := map[string]Beat{}
	var targets []string
	for id, m := range n.members {
		if id != n.cfg.ID {
			switch quiet := now.Sub(m.Seen); {
			case quiet >= n.cfg.DeadAfter:
				m.State = Dead
			case quiet >= n.cfg.SuspectAfter:
				m.State = Suspect
			}
		}
		if m.State == Dead {
			continue
		}
		digest[id] = m.Beat
		if id != n.cfg.ID {
			targets = append(targets, id)
		}
	}
	n.mu.Unlock()

	// Seeds are always candidates, so a node that knows nobody, or whose
	// whole view died in a partition, can find the cluster again.
	for _, s := range n.cfg.Seeds {
		if s != n.cfg.ID && !slices.Contains(targets, s) {
			targets = append(targets, s)
		}
	}
	slices.Sort(targets) // map order is random; the seeded shuffle must not be
	n.rng.Shuffle(len(targets), func(i, j int) { targets[i], targets[j] = targets[j], targets[i] })
	for _, to := range targets[:min(n.cfg.Fanout, len(targets))] {
		n.cfg.Transport.Send(Gossip{From: n.cfg.ID, To: to, Members: digest})
	}
}

// Members returns this node's table, sorted by ID.
func (n *Node) Members() []Member {
	n.mu.Lock()
	defer n.mu.Unlock()
	out := make([]Member, 0, len(n.members))
	for _, m := range n.members {
		out = append(out, *m)
	}
	slices.SortFunc(out, func(a, b Member) int { return cmp.Compare(a.ID, b.ID) })
	return out
}

// Alive returns the IDs of members believed alive, this one included,
// sorted. It's the list a client-side load balancer or the shard ring
// should use.
func (n *Node) Alive() []string {
	var out []string
	for _, m := range n.Members() {
		if m.State == Alive {
			out = append(out, m.ID)
		}
	}
	return out
}
