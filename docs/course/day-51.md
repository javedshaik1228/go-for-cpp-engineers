# Day 51 · Raft, part 2: log replication

Yesterday's cluster agrees on a leader. Today it agrees on a log. The leader
appends client commands and copies them to every follower. It declares each
one committed once a majority has it. Two subtle rules carry the whole
safety argument, and one of them is a famous trap.

| | Session | What you do |
|---|---|---|
| S1 | [Learn](#s1-learn) | AppendEntries and the log matching property. When an entry is committed. Messages that share memory |
| S2 | [Build](#s2-build) | Replicating commands |
| S3 | [Finish and explain](#s3-finish-and-explain) | Get today's tests green, then answer one question out loud |

**By the end of today**:

- Every node applies the leader's commands in the same order.
- A follower that was cut off for a while catches up.
- A new leader never commits an old term's entry by counting copies.

| C++ you know | Go you'll use today |
|---|---|
| `std::vector::resize` to truncate | `log = log[:i]`, which keeps the array and overwrites it on the next `append` |
| Copying a buffer before handing it to another thread | `slices.Clone` before an entry slice goes into a message |
| A callback invoked on the owning strand | `Config.Apply`, called on the node's goroutine in log order |

---

## S1 · Learn {#s1-learn}

20 minutes. Read, and run the snippets that look surprising.

### AppendEntries and the log matching property

<div class="illo" data-illo="raft-log"></div>

The leader keeps, for each follower, `next`: the index of the next entry to
send. Each `MsgApp` carries the entries from `next` on, plus the index and
term of the entry **just before** them. The follower accepts only if its own
log has that entry with that term. That one check gives Raft its **log
matching property**. If two logs have an entry with the same index and term,
they're identical up to it. So a follower that accepts knows its whole log
up to there agrees with the leader's.

If the check fails, the follower rejects, with a hint about where its log
ends, and the leader backs `next` up and tries again. Sometimes the follower
finds entries that conflict with the leader's: same index, different term.
Then it **deletes them and everything after**. They were never committed,
and the leader's log is the truth.

### When an entry is committed

The leader tracks `match` for each follower: the highest index known to
be stored there. An entry is **committed** when a majority stores it, and
committed entries are applied to the state machine, in order, on every
node. Followers learn the commit index from the next `MsgApp`.

Two rules make "committed" permanent:

- **The election restriction.** A node votes only for a candidate whose log
  is at least as up to date as its own. That means a last entry with a
  higher term, or the same term and at least as long. A committed entry is
  on a majority, and every winner needs a majority's votes. Those two
  majorities share a node, which refuses anyone missing the entry. So every
  future leader has every committed entry.
- **A leader commits only entries from its own term by counting.** This is
  the trap, Figure 8 in the Raft paper. A new leader that finds an old
  term's entry on a majority can't call it committed. A different candidate,
  with a longer log from a later term, could still win and overwrite it. So
  the leader commits only entries of its current term. Committing one
  commits everything before it. That's why a new leader immediately appends
  an empty entry of its own term.

### Messages that share memory

The leader sends a slice of its log. Say that slice shares the log's backing
array, and this node later becomes a follower and truncates its log. Then
the next `append` overwrites entries that a message in flight still points
at. In this course's simulated network, messages are Go values in one
process. So the receiver would read entries that change under it: a data
race, and wrong entries. Clone the entries into each message
(`slices.Clone`). A real network serializes them, which copies for you. An
in-process transport doesn't, and that's Day 4's aliasing lesson again.

---

## S2 · Build {#s2-build}

20 minutes.

You synced the tests for this stretch on [Day 50](day-50.md#s2-build). If Day 50 isn't green yet, finish it first.

### Replicating commands {#s2-replicating-commands}

Add to `internal/raft/raft.go`:

- **`Propose`** sends the command to the `Run` goroutine and waits for
  the answer. A non-leader returns an error wrapping `ErrNotLeader`. An
  empty command returns `ErrEmptyCommand`. The leader appends
  `Entry{Term, Index: last+1}`, saves, sends to every follower and
  returns the index (not committed yet).
- **Becoming leader** sets every follower's `next` to the leader's last
  index + 1 and `match` to 0, appends an entry with a nil `Command`, and
  sends to everyone.
- **Sending** (`sendApp`): entries from `next[p]`, at most 64 per message,
  **cloned**, with `LogIndex = next-1`, its term, and the commit index.
- **Receiving `MsgApp`:** reject if you don't have the entry before the
  new ones, with `Match` = min(your last index, `LogIndex`-1) as the hint.
  Otherwise skip entries you already have, truncate at the first
  conflict, append the rest, save if anything changed, set
  `commit = max(commit, min(m.Commit, last new index))`, and reply with
  `Match` = last new index.
- **Receiving `MsgAppResp`:** on a reject, back `next` up to
  `min(next-1, hint+1)` (but not below 1) and send again. On success,
  raise `match` and `next`, try to advance the commit index, and send
  more if the follower is still behind.
- **Advancing the commit index:** the highest index of **this term**
  stored on a majority (the leader counts itself).
- **Applying:** after every event, call `Apply` for each entry from
  `applied+1` to `commit`, in order. The cluster harness ignores the
  leaders' nil-command entries.

`TestReplicateCommitsOnlyThroughTheCurrentTerm` builds the Figure 8
situation by hand: it passes only if counting copies of an older term's
entry doesn't commit it.

```sh
go test -race -run 'Propose|Replicate|Election|Vote' ./internal/raft
```

---

## S3 · Finish and explain {#s3-finish-and-explain}

20 minutes.

Finish today's build step until its tests pass. Then answer the question out loud, as you would to a colleague or an interviewer. Take three or four minutes, then open the model answer to compare.

> In Raft, when is a log entry committed? And why can't a new leader commit
> an entry from an earlier term just because a majority has it?

??? note "Model answer"
    1. **Committed means stored on a majority** by the leader of the
       entry's term. Then it's applied, in order, everywhere, and never
       lost.
    2. **The election restriction** keeps it: voters refuse candidates with
       less up-to-date logs, and any winning majority overlaps the
       majority that stored the entry.
    3. **An older term's entry on a majority isn't safe yet:** a node with a
       later-term entry at that index can still win an election. Its log is
       "more up to date". Then it overwrites the entry.
    4. **So leaders count copies only of their own term's entries.**
       Committing one commits everything before it by the log matching
       property, including the older entries.
    5. **That's why a new leader appends a no-op** of its own term right
       away: it lets earlier entries commit without waiting for a client.

## Wrap-up

Next: [Day 52 · Raft, part 3: failures and deterministic testing](day-52.md), which carries on from here.
