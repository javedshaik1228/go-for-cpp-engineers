package raft_test

import (
	"context"
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"
	"testing/synctest"
	"time"
)

// Day 52: partitions, crashes and many random faults, deterministically.

func TestPartitionedLeaderCannotCommit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newCluster(t, 5)
		old := c.waitLeader()
		minority := []int{old, old%5 + 1}
		var majority []int
		for _, id := range c.ids {
			if !slices.Contains(minority, id) {
				majority = append(majority, id)
			}
		}
		c.partition(minority, majority)

		// The old leader still accepts the proposal, but only 2 of 5 can
		// store it: it never commits.
		if _, err := c.node(old).Propose(context.Background(), []byte("lost")); err != nil {
			t.Fatal(err)
		}
		want := cmds("kept", 3)
		for _, cmd := range want {
			c.propose(cmd, majority...)
		}
		c.waitApplied(want, majority...)
		time.Sleep(time.Second)
		for _, id := range minority {
			if got := c.appliedBy(id); len(got) != 0 {
				t.Fatalf("node %d in the minority applied %v", id, got)
			}
		}

		c.heal()
		c.waitApplied(want, c.ids...) // "lost" was overwritten everywhere
	})
}

func TestCrashAndRestartKeepsTheLogAndTheTerm(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newCluster(t, 3)
		want := cmds("pay", 5)
		for _, cmd := range want {
			c.propose(cmd)
		}
		c.waitApplied(want, c.ids...)
		terms := map[int]uint64{}
		for _, id := range c.ids {
			terms[id] = c.node(id).Status().Term
			c.crash(id)
		}
		time.Sleep(time.Second)
		for _, id := range c.ids {
			c.start(id)
			if got := c.node(id).Status().Term; got < terms[id] {
				t.Fatalf("node %d restarted in term %d, before its saved term %d", id, got, terms[id])
			}
		}
		want = append(want, "after-restart")
		c.propose("after-restart")
		c.waitApplied(want, c.ids...) // each replays its log from index 1
	})
}

func TestRandomFaultsNeverSplitTheLog(t *testing.T) {
	for seed := range uint64(5) {
		t.Run(fmt.Sprint("seed", seed), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rng := rand.New(rand.NewPCG(seed, 7))
				c := newCluster(t, 5)
				proposed := 0
				for round := range 30 {
					switch rng.IntN(4) {
					case 0: // partition into two random groups
						var a, b []int
						for _, id := range c.ids {
							if rng.IntN(2) == 0 {
								a = append(a, id)
							} else {
								b = append(b, id)
							}
						}
						c.partition(a, b)
					case 1: // crash someone, or restart someone down
						id := c.ids[rng.IntN(len(c.ids))]
						if c.isDown(id) {
							c.start(id)
						} else {
							c.crash(id)
						}
					case 2:
						c.heal()
					}
					// Propose to whoever thinks it leads; it may never commit.
					for _, l := range c.leaders(c.ids) {
						proposed++
						_, _ = c.node(l).Propose(context.Background(), []byte(fmt.Sprint("r", round, "-", proposed)))
					}
					time.Sleep(time.Duration(50+rng.IntN(400)) * time.Millisecond)
					c.checkPrefixes()
				}

				// Repair everything; the cluster must converge.
				c.heal()
				for _, id := range c.ids {
					if c.isDown(id) {
						c.start(id)
					}
				}
				c.propose("final")
				time.Sleep(2 * time.Second)
				c.checkPrefixes()
				want := c.appliedBy(c.waitLeader())
				if len(want) == 0 || want[len(want)-1] != "final" {
					t.Fatalf("the leader applied %v, want it to end with final", want)
				}
				c.waitApplied(want, c.ids...)
			})
		})
	}
}
