// Package raft is a small, complete Raft (Ongaro and Ousterhout, 2014):
// leader election, log replication, and persistence across crashes. It
// leaves out snapshots, membership changes and pre-vote, which production
// libraries such as etcd/raft add.
//
// Each Node is one goroutine (Run) that owns all of its state and reacts to
// three things: a message, a proposal or its timer. Messages go out
// through a Transport and come in through Deliver; neither blocks, so a
// slow or partitioned peer can never stall a node. That shape is also
// what makes Raft testable: the tests plug in a simulated network and run
// whole clusters inside a synctest bubble, with partitions and crashes, in
// milliseconds of real time and the same way every run.
package raft

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"sync"
	"time"
)

// Role is a node's part in the current term.
type Role int

const (
	Follower Role = iota
	Candidate
	Leader
)

func (r Role) String() string { return [...]string{"follower", "candidate", "leader"}[r] }

// Entry is one command in the replicated log. Indexes start at 1. A new
// leader appends an entry with a nil Command to commit its term.
type Entry struct {
	Term    uint64
	Index   uint64
	Command []byte
}

// MsgType says what a Message is.
type MsgType int

const (
	MsgVote     MsgType = iota // RequestVote
	MsgVoteResp                // its reply
	MsgApp                     // AppendEntries, also the heartbeat
	MsgAppResp                 // its reply
)

func (t MsgType) String() string {
	return [...]string{"MsgVote", "MsgVoteResp", "MsgApp", "MsgAppResp"}[t]
}

// Message is every RPC and reply in one struct, as etcd/raft does it.
type Message struct {
	Type     MsgType
	From, To int
	Term     uint64
	// MsgVote: the candidate's last entry. MsgApp: the entry just before
	// Entries, which the follower must already have.
	LogIndex, LogTerm uint64
	Entries           []Entry
	Commit            uint64 // MsgApp: the leader's commit index
	Reject            bool   // replies: vote refused, or append didn't match
	// MsgAppResp: on success, the last index now matching the leader; on a
	// reject, a hint for where to retry from.
	Match uint64
}

// Transport sends a message to m.To. Send must not block; dropping a
// message is fine, as on a real network.
type Transport interface {
	Send(m Message)
}

// HardState is what a node must persist before it answers: its term and
// whom it voted for in that term (0 for nobody).
type HardState struct {
	Term uint64
	Vote int
}

// Storage keeps a node's HardState and log across crashes. Save must be
// durable when it returns.
type Storage interface {
	Load() (HardState, []Entry)
	Save(hs HardState, log []Entry)
}

// MemStorage is a Storage that survives a node's restart in the same
// process, which is what the tests' crashes are. Safe for concurrent use.
type MemStorage struct {
	mu  sync.Mutex
	hs  HardState
	log []Entry
}

func (s *MemStorage) Load() (HardState, []Entry) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hs, slices.Clone(s.log)
}

func (s *MemStorage) Save(hs HardState, log []Entry) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hs, s.log = hs, slices.Clone(log)
}

// Config sets up a Node.
type Config struct {
	ID        int   // 1 or more
	Peers     []int // every member's ID, this one's included
	Transport Transport
	Storage   Storage
	// Apply is called on the node's goroutine with each committed entry,
	// in log order. After a restart it's called again from index 1.
	Apply func(Entry)
	// ElectionTimeout is the base: each wait is random in [T, 2T).
	ElectionTimeout   time.Duration // default 150ms
	HeartbeatInterval time.Duration // default ElectionTimeout/3
	Seed              uint64        // for the random timeouts
}

// Status is a snapshot of a node's view.
type Status struct {
	ID        int
	Term      uint64
	Role      Role
	Leader    int // 0 when unknown
	Commit    uint64
	LastIndex uint64
}

var (
	// ErrNotLeader is returned by Propose on a node that isn't the leader.
	ErrNotLeader = errors.New("raft: not the leader")
	// ErrEmptyCommand is returned by Propose for an empty command.
	ErrEmptyCommand = errors.New("raft: empty command")
)

const maxBatch = 64 // entries per MsgApp

type proposal struct {
	cmd   []byte
	reply chan proposed
}

type proposed struct {
	index uint64
	err   error
}

// Node is one member of a Raft cluster.
type Node struct {
	id    int
	peers []int // the other members
	cfg   Config
	rng   *rand.Rand

	inbox     chan Message
	proposals chan proposal

	// Persistent state, saved before replying.
	term uint64
	vote int
	log  []Entry

	// Volatile state, rebuilt on every start.
	role    Role
	leader  int
	commit  uint64
	applied uint64
	votes   map[int]bool
	next    map[int]uint64 // leader: next index to send each peer
	match   map[int]uint64 // leader: highest index known on each peer
	timer   *time.Timer

	mu     sync.Mutex
	status Status
}

// New returns a node with the state saved in cfg.Storage. Call Run to
// start it.
func New(cfg Config) *Node {
	if cfg.ElectionTimeout <= 0 {
		cfg.ElectionTimeout = 150 * time.Millisecond
	}
	if cfg.HeartbeatInterval <= 0 {
		cfg.HeartbeatInterval = cfg.ElectionTimeout / 3
	}
	hs, log := cfg.Storage.Load()
	n := &Node{
		id:        cfg.ID,
		peers:     slices.DeleteFunc(slices.Clone(cfg.Peers), func(p int) bool { return p == cfg.ID }),
		cfg:       cfg,
		rng:       rand.New(rand.NewPCG(cfg.Seed, uint64(cfg.ID))),
		inbox:     make(chan Message, 1024),
		proposals: make(chan proposal),
		term:      hs.Term,
		vote:      hs.Vote,
		log:       log,
	}
	n.publish()
	return n
}

// Deliver hands the node a message from the network. It never blocks: if
// the node is far behind, the message is dropped and Raft's retries cover it.
func (n *Node) Deliver(m Message) {
	select {
	case n.inbox <- m:
	default:
	}
}

// Propose appends cmd to the log if this node leads, and returns its index.
// The entry isn't committed yet: it is once Apply sees it.
func (n *Node) Propose(ctx context.Context, cmd []byte) (uint64, error) {
	if len(cmd) == 0 {
		return 0, ErrEmptyCommand
	}
	p := proposal{cmd: cmd, reply: make(chan proposed, 1)}
	select {
	case n.proposals <- p:
	case <-ctx.Done():
		return 0, ctx.Err()
	}
	select {
	case r := <-p.reply:
		return r.index, r.err
	case <-ctx.Done():
		return 0, ctx.Err()
	}
}

// Status returns the node's current view.
func (n *Node) Status() Status {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.status
}

// Run is the node's event loop. It returns ctx's error when ctx is done.
func (n *Node) Run(ctx context.Context) error {
	n.role, n.leader, n.commit, n.applied = Follower, 0, 0, 0
	n.timer = time.NewTimer(n.electionTimeout())
	defer n.timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case m := <-n.inbox:
			n.step(m)
		case p := <-n.proposals:
			idx, err := n.propose(p.cmd)
			p.reply <- proposed{idx, err}
		case <-n.timer.C:
			n.tick()
		}
		n.applyCommitted()
		n.publish()
	}
}

// ---- time ----------------------------------------------------------------

func (n *Node) electionTimeout() time.Duration {
	base := n.cfg.ElectionTimeout
	return base + time.Duration(n.rng.Int64N(int64(base)))
}

func (n *Node) tick() {
	if n.role == Leader {
		n.broadcast()
		n.timer.Reset(n.cfg.HeartbeatInterval)
		return
	}
	n.campaign()
}

// ---- roles ---------------------------------------------------------------

func (n *Node) becomeFollower(term uint64, leader int) {
	if term > n.term {
		n.term, n.vote = term, 0
		n.persist()
	}
	n.role, n.leader = Follower, leader
	n.timer.Reset(n.electionTimeout())
}

func (n *Node) campaign() {
	n.role, n.leader = Candidate, 0
	n.term++
	n.vote = n.id
	n.persist()
	n.votes = map[int]bool{n.id: true}
	n.timer.Reset(n.electionTimeout())
	if n.quorum(len(n.votes)) {
		n.becomeLeader()
		return
	}
	for _, p := range n.peers {
		n.send(Message{Type: MsgVote, To: p, LogIndex: n.lastIndex(), LogTerm: n.termAt(n.lastIndex())})
	}
}

func (n *Node) becomeLeader() {
	n.role, n.leader = Leader, n.id
	n.next, n.match = map[int]uint64{}, map[int]uint64{}
	for _, p := range n.peers {
		n.next[p] = n.lastIndex() + 1
	}
	// An entry from its own term lets the new leader commit everything
	// before it (it can't commit an older term's entries by counting).
	n.appendEntry(nil)
	n.broadcast()
	n.maybeCommit()
	n.timer.Reset(n.cfg.HeartbeatInterval)
}

func (n *Node) quorum(k int) bool { return k > (len(n.peers)+1)/2 }

// ---- messages ------------------------------------------------------------

func (n *Node) send(m Message) {
	m.From, m.Term = n.id, n.term
	n.cfg.Transport.Send(m)
}

func (n *Node) step(m Message) {
	switch {
	case m.Term > n.term:
		leader := 0
		if m.Type == MsgApp {
			leader = m.From
		}
		n.becomeFollower(m.Term, leader)
	case m.Term < n.term:
		// A stale candidate or leader: tell it the term so it steps down.
		switch m.Type {
		case MsgVote:
			n.send(Message{Type: MsgVoteResp, To: m.From, Reject: true})
		case MsgApp:
			n.send(Message{Type: MsgAppResp, To: m.From, Reject: true})
		}
		return
	}
	switch m.Type {
	case MsgVote:
		n.handleVote(m)
	case MsgVoteResp:
		if n.role == Candidate && !m.Reject {
			n.votes[m.From] = true
			if n.quorum(len(n.votes)) {
				n.becomeLeader()
			}
		}
	case MsgApp:
		n.handleApp(m)
	case MsgAppResp:
		if n.role == Leader {
			n.handleAppResp(m)
		}
	}
}

func (n *Node) handleVote(m Message) {
	last := n.lastIndex()
	upToDate := m.LogTerm > n.termAt(last) || (m.LogTerm == n.termAt(last) && m.LogIndex >= last)
	grant := (n.vote == 0 || n.vote == m.From) && upToDate
	if grant {
		n.vote = m.From
		n.persist()
		n.timer.Reset(n.electionTimeout())
	}
	n.send(Message{Type: MsgVoteResp, To: m.From, Reject: !grant})
}

func (n *Node) handleApp(m Message) {
	n.becomeFollower(m.Term, m.From) // a candidate in this term gives way
	last := n.lastIndex()
	if m.LogIndex > last || n.termAt(m.LogIndex) != m.LogTerm {
		n.send(Message{Type: MsgAppResp, To: m.From, Reject: true, Match: min(last, m.LogIndex-1)})
		return
	}
	changed := false
	for _, e := range m.Entries {
		if e.Index <= n.lastIndex() {
			if n.termAt(e.Index) == e.Term {
				continue // already have it
			}
			n.log = n.log[:e.Index-1] // a conflict: drop it and everything after
		}
		n.log = append(n.log, e)
		changed = true
	}
	if changed {
		n.persist()
	}
	lastNew := m.LogIndex + uint64(len(m.Entries))
	n.commit = max(n.commit, min(m.Commit, lastNew))
	n.send(Message{Type: MsgAppResp, To: m.From, Match: lastNew})
}

func (n *Node) handleAppResp(m Message) {
	p := m.From
	if m.Reject {
		n.next[p] = max(1, min(n.next[p]-1, m.Match+1))
		n.sendApp(p)
		return
	}
	n.match[p] = max(n.match[p], m.Match)
	n.next[p] = max(n.next[p], m.Match+1)
	n.maybeCommit()
	if n.next[p] <= n.lastIndex() {
		n.sendApp(p)
	}
}

func (n *Node) broadcast() {
	for _, p := range n.peers {
		n.sendApp(p)
	}
}

func (n *Node) sendApp(p int) {
	prev := n.next[p] - 1
	end := min(n.lastIndex(), prev+maxBatch)
	n.send(Message{
		Type: MsgApp, To: p, LogIndex: prev, LogTerm: n.termAt(prev),
		// A copy: this node may truncate its log later, and the message
		// mustn't change under the receiver.
		Entries: slices.Clone(n.log[prev:end]),
		Commit:  n.commit,
	})
}

// maybeCommit commits the highest index of this term stored on a majority.
func (n *Node) maybeCommit() {
	for i := n.lastIndex(); i > n.commit && n.termAt(i) == n.term; i-- {
		count := 1 // this node
		for _, p := range n.peers {
			if n.match[p] >= i {
				count++
			}
		}
		if n.quorum(count) {
			n.commit = i
			return
		}
	}
}

// ---- log -----------------------------------------------------------------

func (n *Node) propose(cmd []byte) (uint64, error) {
	if n.role != Leader {
		return 0, fmt.Errorf("%w (node %d thinks %d leads)", ErrNotLeader, n.id, n.leader)
	}
	idx := n.appendEntry(cmd)
	n.broadcast()
	n.maybeCommit()
	return idx, nil
}

func (n *Node) appendEntry(cmd []byte) uint64 {
	idx := n.lastIndex() + 1
	n.log = append(n.log, Entry{Term: n.term, Index: idx, Command: cmd})
	n.persist()
	return idx
}

func (n *Node) lastIndex() uint64 { return uint64(len(n.log)) }

func (n *Node) termAt(i uint64) uint64 {
	if i == 0 || i > n.lastIndex() {
		return 0
	}
	return n.log[i-1].Term
}

func (n *Node) persist() {
	n.cfg.Storage.Save(HardState{Term: n.term, Vote: n.vote}, n.log)
}

func (n *Node) applyCommitted() {
	for n.applied < n.commit {
		n.applied++
		if n.cfg.Apply != nil {
			n.cfg.Apply(n.log[n.applied-1])
		}
	}
}

func (n *Node) publish() {
	n.mu.Lock()
	n.status = Status{ID: n.id, Term: n.term, Role: n.role, Leader: n.leader, Commit: n.commit, LastIndex: n.lastIndex()}
	n.mu.Unlock()
}
