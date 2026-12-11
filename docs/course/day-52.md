# Day 52 · Raft, part 3: failures and deterministic testing

A consensus algorithm is only as good as the tests that try to break it. The
bugs live in the rare interleavings: a partition at the wrong moment, a
crash between two writes. Today you make your Raft survive partitions and
crashes. And you see how `synctest` turns a distributed system into one you
can test deterministically, at thousands of faults a second.

| | Session | What you do |
|---|---|---|
| S1 | [Learn](#s1-learn) | What a crash may forget. Deterministic simulation. What this Raft leaves out |
| S2 | [Build](#s2-build) | Partitions and crashes under `synctest` |
| S3 | [Finish and explain](#s3-finish-and-explain) | Get the milestone's tests green, then the interview drill |

**By the end of today** your Raft passes three tests. They are a partitioned
leader, a whole cluster that crashes and restarts, and five seeds of thirty
random faults each. Two nodes never apply different commands at the same
position.

| C++ you know | Go you'll use today |
|---|---|
| `fsync` before acknowledging | `Storage.Save` before any reply that depends on it |
| A fake clock injected into code under test | `testing/synctest`: every `time` call in the bubble uses a fake clock, no injection needed |
| Property-based testing with a fixed seed | A seeded `math/rand/v2` driving faults, checking an invariant after every step |

---

## S1 · Learn {#s1-learn}

20 minutes. Read, and run the snippets that look surprising.

### What a crash may forget

Raft splits a node's state in two:

- **Persistent:** the current term, the vote in that term, and the log.
  These must reach disk **before** the node replies to anything that
  depends on them. A node that grants a vote, crashes and forgets could
  vote again in the same term. A follower that acknowledges entries it
  hadn't saved could let the leader count a majority that doesn't exist.
- **Volatile:** role, leader, commit index, what's been applied, the
  leader's `next` and `match`. All of it can be rebuilt: the commit index
  comes back with the next heartbeat, and the state machine replays the
  log from the start.

Replaying from index 1 on every restart is fine for a test and too slow
for a real ledger. Production Raft **snapshots** the state machine
periodically, discards the log up to the snapshot, and sends the snapshot
to followers that fall too far behind.

### Deterministic simulation

Testing a distributed system on a real network gives you flaky tests: the
interesting interleavings are rare, and when one fails you can't replay
it. The industry answer is **deterministic simulation**, made famous by FoundationDB and TigerBeetle:

1. Run every node in one process.
2. Replace the network, disk and clock with simulated ones.
3. Drive everything from one random seed.
4. Inject faults far more often than reality would.

A failing seed reproduces exactly.

Go 1.25's `testing/synctest` gives you most of that for free:

- Inside `synctest.Test`, every goroutine runs in a **bubble** with a fake
  clock. Time only moves forward when every goroutine in the bubble is
  blocked, and then it jumps straight to the next timer. A 5-second
  election scenario runs in microseconds.
- `synctest.Wait()` returns once every other goroutine in the bubble is
  blocked: "let the system settle", without sleeping.
- The test's network (`sim_test.go`) delivers each message 1ms of fake
  time later with `time.AfterFunc`, unless the link is cut or a node is
  down when it arrives.

What it doesn't give you is control over goroutine **scheduling**: two
events at the same fake instant can run in either order. So the tests
check **properties** that must hold in every order, rather than exact
traces. The key one is Raft's **state machine safety**: no two nodes ever
apply different commands at the same index. `checkPrefixes` asserts it
after every step of every random run.

### What this Raft leaves out

Know these by name. Interviewers ask:

- **Snapshots and log compaction**, above.
- **Membership changes:** adding a node safely needs joint consensus or
  one-at-a-time changes.
- **Pre-vote:** a node that was partitioned keeps raising its term, and
  when it returns it forces a healthy leader to step down. Pre-vote asks
  "would you vote for me?" without raising terms first.
- **Linearizable reads:** a leader can't just read its own state, because
  it might be deposed without knowing. It checks leadership with a
  heartbeat round first (ReadIndex) or uses a lease that relies on bounded
  clock drift.
- **Batching and pipelining**, which production libraries need for
  throughput.

---

## S2 · Build {#s2-build}

20 minutes.

You synced the tests for this stretch on [Day 50](day-50.md#s2-build). If Day 51 isn't green yet, finish it first.

### Partitions and crashes under `synctest` {#s2-partitions-and-crashes}

If yesterday's rules are right, most of today is running the failure
tests and fixing what they find. What they check:

- **`TestPartitionedLeaderCannotCommit`:** a five-node cluster splits two
  against three with the leader in the minority. The old leader still
  accepts a proposal but can never commit it. The majority elects a new
  leader and commits other commands. After healing, the minority's
  uncommitted entry is overwritten everywhere. If yours fails here, check
  the conflict truncation in `MsgApp` handling.
- **`TestCrashAndRestartKeepsTheLogAndTheTerm`:** every node crashes and
  restarts from its `MemStorage`. Terms must not go backwards, and each
  node replays its log from index 1. If yours fails, find the state
  change you made without calling `Storage.Save`.
- **`TestRandomFaultsNeverSplitTheLog`:** five seeds, thirty rounds each, of
  random partitions, crashes, restarts and proposals. It checks state
  machine safety after every round. Then it heals everything, and checks
  that the cluster converges.

Then the whole milestone under the race detector. If it reports a race
in `raft`, it's almost always a message sharing memory with a log:
re-read Day 51's note on cloning.

```sh
go test -race -run 'Partition|Crash|RandomFaults' ./internal/raft
go test -race -count=3 ./internal/raft
go test -race ./...   # the whole milestone
```

!!! tip "Break it on purpose"
    Delete the `upToDate` check from vote handling, or the term check from
    the commit rule, and run the tests again. Which test catches each? A
    test suite you've seen fail is one you can trust.

---

## S3 · Finish and explain {#s3-finish-and-explain}

20 minutes.

Finish today's build step until its tests pass. Then answer the question out loud, as you would to a colleague or an interviewer. Take three or four minutes, then open the model answer to compare.

> Walk me through what happens in a five-node Raft cluster when the
> leader is partitioned away with one follower, and then the partition
> heals.

??? note "Model answer"
    **What's being tested.** Whether you can trace the protocol through a
    failure, and name the guarantee at each step rather than reciting the
    paper.

    **Senior-level outline.**

    1. **The minority side (old leader plus one):** the leader keeps
       accepting proposals and appending them, but can only get two of five
       acknowledgements, so nothing it appends commits. Clients see
       timeouts, not false successes.
    2. **The majority side (three nodes):** their election timers fire, one
       wins a majority in a higher term, and it commits new entries with
       three of five.
    3. **Two leaders exist at once,** in different terms. That's allowed.
       Only one can commit, and that's what safety needs.
    4. **On healing:** the old leader sees the higher term in the first
       message it gets and steps down. Its uncommitted entries conflict with
       the new leader's log and are truncated. The new leader's entries are
       replicated to both returning nodes.
    5. **Nothing committed is lost:** every committed entry is on a
       majority, and the election restriction guarantees any leader has it.
    6. **What clients must do:** retry timed-out proposals on the new
       leader with an idempotency key, because a timeout doesn't say whether
       the command committed.

    **Follow-ups to expect.** "What if the partition was one node alone,
    and it comes back with a huge term?" (it disrupts the healthy leader, and pre-vote prevents that). "How do you read linearizably?" (ReadIndex or
    leader leases).

## Wrap-up

The third milestone is done: a working consensus algorithm, and a way to
test distributed code that's deterministic and fast.

Next: [Day 53 · Two-phase commit and sagas](day-53.md).
