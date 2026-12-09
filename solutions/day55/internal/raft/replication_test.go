package raft_test

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"example.com/payd/internal/raft"
)

// Day 51: log replication.

func TestProposeOnAFollowerFails(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newCluster(t, 3)
		l := c.waitLeader()
		f := l%3 + 1
		if _, err := c.node(f).Propose(context.Background(), []byte("x")); !errors.Is(err, raft.ErrNotLeader) {
			t.Fatalf("propose on follower %d: err = %v, want ErrNotLeader", f, err)
		}
		if _, err := c.node(l).Propose(context.Background(), nil); !errors.Is(err, raft.ErrEmptyCommand) {
			t.Fatalf("empty command: err = %v, want ErrEmptyCommand", err)
		}
	})
}

func TestReplicateCommandsInOrder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newCluster(t, 3)
		want := cmds("pay", 20)
		var last uint64
		for _, cmd := range want {
			idx := c.propose(cmd)
			if idx <= last {
				t.Fatalf("index %d after %d: indexes must grow", idx, last)
			}
			last = idx
		}
		c.waitApplied(want, c.ids...)
	})
}

func TestReplicateToALaggingFollower(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newCluster(t, 3)
		l := c.waitLeader()
		f := l%3 + 1
		var others []int
		for _, id := range c.ids {
			if id != f {
				others = append(others, id)
			}
		}
		c.partition([]int{f}, others)
		want := cmds("pay", 10)
		for _, cmd := range want {
			c.propose(cmd, others...)
		}
		c.waitApplied(want, others...) // a majority is enough to commit
		if got := c.appliedBy(f); len(got) != 0 {
			t.Fatalf("the cut-off follower applied %v", got)
		}

		c.heal()
		c.waitApplied(want, c.ids...)
	})
}

func TestReplicateLongLogsInBatches(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newCluster(t, 3)
		l := c.waitLeader()
		f := l%3 + 1
		c.crash(f)
		want := cmds("pay", 300) // more than one MsgApp's worth
		for _, cmd := range want {
			if _, err := c.node(l).Propose(context.Background(), []byte(cmd)); err != nil {
				t.Fatal(err)
			}
		}
		c.start(f)
		c.waitApplied(want, c.ids...)
	})
}

func TestReplicateKeepsCommittedEntriesAcrossLeaders(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newCluster(t, 3)
		first := cmds("a", 5)
		for _, cmd := range first {
			c.propose(cmd)
		}
		c.waitApplied(first, c.ids...)

		old := c.waitLeader()
		c.crash(old)
		var rest []int
		for _, id := range c.ids {
			if id != old {
				rest = append(rest, id)
			}
		}
		second := cmds("b", 5)
		for _, cmd := range second {
			c.propose(cmd, rest...)
		}
		c.start(old)
		time.Sleep(time.Second)
		c.waitApplied(append(first, second...), c.ids...)
	})
}

func TestReplicateCommitsOnlyThroughTheCurrentTerm(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// Node 1 has entries from terms 1 and 2 that may never have been
		// committed. It wins term 3 with node 2's vote.
		rec := &recorder{}
		store := &raft.MemStorage{}
		store.Save(raft.HardState{Term: 2}, []raft.Entry{{Term: 1, Index: 1, Command: []byte("a")}, {Term: 2, Index: 2, Command: []byte("b")}})
		n := raft.New(raft.Config{ID: 1, Peers: []int{1, 2, 3}, Transport: rec, Storage: store, ElectionTimeout: 100 * time.Millisecond})
		go func() { _ = n.Run(t.Context()) }()

		time.Sleep(200 * time.Millisecond) // it times out and campaigns in term 3
		synctest.Wait()
		term := n.Status().Term
		n.Deliver(raft.Message{Type: raft.MsgVoteResp, From: 2, To: 1, Term: term})
		synctest.Wait()
		if st := n.Status(); st.Role != raft.Leader || st.LastIndex != 3 {
			t.Fatalf("status %+v: want leader with its no-op at index 3", st)
		}

		// Node 2 confirms entries 1 and 2 but not the new term's entry 3.
		// Entry 2 is on a majority, yet it's from an older term: counting
		// replicas can't commit it (Raft paper, figure 8).
		n.Deliver(raft.Message{Type: raft.MsgAppResp, From: 2, To: 1, Term: term, Match: 2})
		synctest.Wait()
		if c := n.Status().Commit; c != 0 {
			t.Fatalf("commit = %d: an older term's entry was committed by counting", c)
		}
		n.Deliver(raft.Message{Type: raft.MsgAppResp, From: 2, To: 1, Term: term, Match: 3})
		synctest.Wait()
		if c := n.Status().Commit; c != 3 {
			t.Fatalf("commit = %d, want 3 once this term's entry is on a majority", c)
		}
	})
}
