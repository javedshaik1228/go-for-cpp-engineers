package raft_test

import (
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"example.com/payd/internal/raft"
)

// Day 50: terms and elections.

func TestElectionPicksOneLeader(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newCluster(t, 3)
		l := c.waitLeader()
		term := c.node(l).Status().Term

		time.Sleep(5 * time.Second) // heartbeats keep everyone following
		if got := c.waitLeader(); got != l {
			t.Fatalf("leader changed from %d to %d without a failure", l, got)
		}
		for _, id := range c.ids {
			st := c.node(id).Status()
			if st.Term != term || st.Leader != l {
				t.Fatalf("node %d: term %d leader %d; want term %d leader %d", id, st.Term, st.Leader, term, l)
			}
		}
	})
}

func TestElectionAfterTheLeaderCrashes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newCluster(t, 3)
		old := c.waitLeader()
		oldTerm := c.node(old).Status().Term

		c.crash(old)
		var rest []int
		for _, id := range c.ids {
			if id != old {
				rest = append(rest, id)
			}
		}
		l := c.waitLeader(rest...)
		if term := c.node(l).Status().Term; term <= oldTerm {
			t.Fatalf("new leader %d has term %d, want more than %d", l, term, oldTerm)
		}
	})
}

func TestElectionNeedsAMajority(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newCluster(t, 3)
		l := c.waitLeader()
		var last int
		for _, id := range c.ids {
			if id != l {
				c.crash(id)
				last = id
				break
			}
		}
		c.crash(l)
		survivor := 6 - l - last // ids are 1, 2, 3
		before := c.node(survivor).Status().Term

		time.Sleep(3 * time.Second)
		st := c.node(survivor).Status()
		if st.Role == raft.Leader {
			t.Fatal("one node of three elected itself")
		}
		if st.Term <= before {
			t.Fatalf("a lone node should keep campaigning: term %d, was %d", st.Term, before)
		}
	})
}

func TestElectionHigherTermMakesALeaderStepDown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newCluster(t, 5)
		old := c.waitLeader()
		var rest []int
		for _, id := range c.ids {
			if id != old {
				rest = append(rest, id)
			}
		}
		c.partition([]int{old}, rest)
		l := c.waitLeader(rest...)
		if c.node(old).Status().Role != raft.Leader {
			t.Fatal("cut off alone, the old leader can't know it was replaced yet")
		}

		c.heal()
		time.Sleep(time.Second)
		if got := c.leaders(c.ids); len(got) != 1 || got[0] != l {
			t.Fatalf("after healing, leaders = %v; want only %d", got, l)
		}
		if st := c.node(old).Status(); st.Leader != l {
			t.Fatalf("the old leader follows %d, want %d", st.Leader, l)
		}
	})
}

// recorder is a Transport that keeps what a single node sends.
type recorder struct {
	mu   sync.Mutex
	sent []raft.Message
}

func (r *recorder) Send(m raft.Message) { r.mu.Lock(); r.sent = append(r.sent, m); r.mu.Unlock() }

func (r *recorder) votes() map[int]bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := map[int]bool{}
	for _, m := range r.sent {
		if m.Type == raft.MsgVoteResp {
			out[m.To] = !m.Reject
		}
	}
	return out
}

func TestVoteOncePerTerm(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rec := &recorder{}
		store := &raft.MemStorage{}
		n := raft.New(raft.Config{ID: 1, Peers: []int{1, 2, 3}, Transport: rec, Storage: store, ElectionTimeout: time.Hour})
		ctx := t.Context()
		go func() { _ = n.Run(ctx) }()

		n.Deliver(raft.Message{Type: raft.MsgVote, From: 2, To: 1, Term: 1})
		n.Deliver(raft.Message{Type: raft.MsgVote, From: 3, To: 1, Term: 1})
		n.Deliver(raft.Message{Type: raft.MsgVote, From: 2, To: 1, Term: 1}) // a retry
		synctest.Wait()

		got := rec.votes()
		if !got[2] || got[3] {
			t.Fatalf("votes in term 1 = %v; want granted to 2 (twice is fine) and refused to 3", got)
		}
		if hs, _ := store.Load(); hs != (raft.HardState{Term: 1, Vote: 2}) {
			t.Fatalf("saved %+v before replying; want {Term:1 Vote:2}", hs)
		}
	})
}

func TestVoteRefusedToAStaleLog(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rec := &recorder{}
		store := &raft.MemStorage{}
		store.Save(raft.HardState{Term: 3}, []raft.Entry{{Term: 1, Index: 1}, {Term: 3, Index: 2}})
		n := raft.New(raft.Config{ID: 1, Peers: []int{1, 2, 3}, Transport: rec, Storage: store, ElectionTimeout: time.Hour})
		go func() { _ = n.Run(t.Context()) }()

		// 2's log ends in an older term; 3's is as long but older too.
		n.Deliver(raft.Message{Type: raft.MsgVote, From: 2, To: 1, Term: 4, LogIndex: 5, LogTerm: 2})
		n.Deliver(raft.Message{Type: raft.MsgVote, From: 3, To: 1, Term: 5, LogIndex: 2, LogTerm: 1})
		synctest.Wait()
		if got := rec.votes(); got[2] || got[3] {
			t.Fatalf("votes = %v: a candidate whose log is behind must not win", got)
		}
		if st := n.Status(); st.Term != 5 {
			t.Fatalf("term = %d: a higher term is adopted even when the vote is refused", st.Term)
		}
	})
}
