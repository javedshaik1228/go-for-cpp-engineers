# Day 50 · Raft, part 1: terms and elections

Quorums keep copies of data, but they don't make replicas agree on an
**order** of operations, and a ledger needs one. That's the consensus
problem, and Raft is the algorithm etcd, Consul, CockroachDB and TiKV use
to solve it. Over three days you build a small, complete Raft. Today: how
a cluster chooses a leader, and why it never chooses two.

| | Session | What you do |
|---|---|---|
| S1 | [Learn](#s1-learn) | What consensus buys you. Terms, roles and votes. One goroutine owns the state |
| S2 | [Build](#s2-build) | Leader election on a simulated network |
| S3 | [Finish and explain](#s3-finish-and-explain) | Get today's tests green, then answer one question out loud |

**By the end of today** a three- or five-node `internal/raft` cluster elects
one leader within half a second of fake time. It elects another when the
leader crashes, and refuses to elect anyone without a majority.

| C++ you know | Go you'll use today |
|---|---|
| An Asio strand, or an actor with a mailbox | One `Run` goroutine that owns all the node's state, fed by channels |
| A `std::variant` of message types | One `Message` struct with a `Type`, as etcd/raft does it |
| Seeding `std::mt19937` for reproducible runs | `rand.New(rand.NewPCG(seed, id))` from `math/rand/v2` |

---

## S1 · Learn {#s1-learn}

20 minutes. Read, and run the snippets that look surprising.

### What consensus buys you

A **replicated state machine**: every node starts in the same state, and
applies the same commands in the same order. So they all end in the same
state. If the commands are "post this ledger entry", every replica's ledger
is identical. The hard part is agreeing on the order while nodes crash and
messages are lost, delayed or duplicated.

Raft (Ongaro and Ousterhout, 2014) splits the problem in three:

1. **Leader election:** one node at a time decides the order. Today.
2. **Log replication:** the leader appends commands to its log and copies
   them to the others. A command is **committed** once a majority stores
   it. Tomorrow.
3. **Safety:** a committed command is never lost or reordered, whatever
   fails. Both days, and Day 52 tests it.

A cluster of 2f + 1 nodes survives f failures: three nodes tolerate one,
five tolerate two. An even number adds nothing (four nodes still need
three for a majority), which is why clusters are 3 or 5.

### Terms, roles and votes

<div class="illo" data-illo="raft-election"></div>

Time is divided into **terms**, numbered 1, 2, 3…, each starting with an
election. A term number acts as a logical clock. Every message carries the
sender's term. A node that sees a larger term than its own adopts it, and
becomes a follower at once. A stale leader learns it's stale from the first
reply it gets.

- A **follower** waits. Each heartbeat from the leader resets its
  election timer.
- If the timer fires, it becomes a **candidate**: it increments its term,
  votes for itself and asks every other node for its vote.
- A node grants **at most one vote per term**, to the first candidate that
  asks. (The candidate's log must also be at least as up to date as its own:
  that's tomorrow's rule.) With one vote per node per term, two candidates
  can't both get a majority: **at most one leader per term**.
- A candidate with votes from a majority becomes **leader** and starts
  sending heartbeats.

Two details make it work:

- **Randomized timeouts.** If every follower timed out together, they'd
  all vote for themselves forever. Each waits a random time between T and
  2T, so usually one starts first and wins before the others wake.
- **Votes are durable.** A node must save its term and vote **before**
  replying. Otherwise it could crash, restart, forget, and vote twice in
  one term.

### One goroutine owns the state

Raft's state (term, vote, log, role) changes on messages, timeouts and
client proposals, any of which can arrive at once. You could guard it
with a mutex. The cleaner Go design is etcd's: **one goroutine owns all
of it** and handles one event at a time from a `select`:

```go
for {
    select {
    case <-ctx.Done():
        return ctx.Err()
    case m := <-n.inbox:
        n.step(m)
    case p := <-n.proposals:
        p.reply <- n.propose(p.cmd)
    case <-n.timer.C:
        n.tick()
    }
}
```

No locks inside the algorithm, and the code reads like the paper. Two rules
keep it healthy. **Sending never blocks**: the transport drops messages
rather than wait, and Raft's retries cover the loss. **Receiving never
blocks**: `Deliver` drops when the inbox is full. A partitioned peer can
then never stall the loop. A small `Status` snapshot behind a mutex lets
tests and metrics read the node's view.

!!! tip "One timer for both jobs"
    Followers and candidates need an election timeout. A leader needs a
    heartbeat interval. One `*time.Timer`, reset to the right duration
    whenever the role changes, does both. Since Go 1.23, `Reset` on a timer
    that has fired but wasn't drained can no longer deliver a stale tick.

---

## S2 · Build {#s2-build}

20 minutes.

### Start

```sh
cd ~/code/payd
course sync 50 .
go test -run 'Election|Vote' ./internal/raft
```

This syncs the tests for Days 50 to 52, all in `internal/raft`.
`sim_test.go` is the simulated network and cluster that the other tests use.
Read it: it's the harness Day 52 is about. The tests are split by day into
`election_test.go`, `replication_test.go` and `failure_test.go`. Tomorrow's
tests call `Propose`, so give it a stub today that returns `ErrNotLeader`
and the package compiles. If Day 49 isn't finished, `course checkpoint 49 .`
restores it.

### The API to implement

```go
// internal/raft
type Role int // Follower, Candidate, Leader
type Entry struct {
    Term, Index uint64
    Command     []byte
}
type MsgType int // MsgVote, MsgVoteResp, MsgApp, MsgAppResp
type Message struct {
    Type              MsgType
    From, To          int
    Term              uint64
    LogIndex, LogTerm uint64
    Entries           []Entry
    Commit            uint64
    Reject            bool
    Match             uint64
}
type Transport interface{ Send(m Message) }
type HardState struct {
    Term uint64
    Vote int
}
type Storage interface {
    Load() (HardState, []Entry)
    Save(hs HardState, log []Entry)
}
type MemStorage struct{ /* zero value ready */ }

type Config struct {
    ID                int
    Peers             []int // every member, this one included
    Transport         Transport
    Storage           Storage
    Apply             func(Entry)
    ElectionTimeout   time.Duration // default 150ms
    HeartbeatInterval time.Duration // default ElectionTimeout/3
    Seed              uint64
}
type Status struct {
    ID     int
    Term   uint64
    Role   Role
    Leader int
    Commit, LastIndex uint64
}
var ErrNotLeader, ErrEmptyCommand error

func New(cfg Config) *Node
func (n *Node) Run(ctx context.Context) error
func (n *Node) Deliver(m Message)
func (n *Node) Propose(ctx context.Context, cmd []byte) (uint64, error)
func (n *Node) Status() Status
```

### Leader election on a simulated network {#s2-leader-election}

Write `internal/raft/raft.go`: the types, `New` (load the saved state),
`Deliver` (a non-blocking send to a buffered inbox), `Run` and these
rules:

- **Timer.** Followers and candidates wait `ElectionTimeout` plus a random
  amount up to the same again. A leader ticks every `HeartbeatInterval`
  and sends a heartbeat, an `MsgApp` with no entries, to every peer.
- **Campaign.** On timeout: become candidate, term + 1, vote for self,
  **save**, then send `MsgVote` to every peer with your last log index
  and term.
- **Any message with a larger term** makes you a follower in that term,
  with no vote yet (save it). A message with a smaller term gets a reject
  reply carrying your term, so its sender steps down.
- **`MsgVote`:** grant the vote if you haven't voted this term, or voted for
  this candidate already. The candidate's log must also be at least as up to
  date as yours. That means a larger last term, or an equal one with an
  index at least as large. Save the vote before replying.
- **`MsgVoteResp`:** a candidate that collects a majority, itself
  included, becomes leader.
- **`MsgApp` in your term** makes you a follower of its sender and resets
  your election timer.

`TestVoteOncePerTerm` drives a single node with a recording transport
and checks the saved `HardState`. The cluster tests run inside
`synctest.Test`: seconds of elections take milliseconds.

```sh
go test -race -run 'Election|Vote' ./internal/raft
```

---

## S3 · Finish and explain {#s3-finish-and-explain}

20 minutes.

Finish today's build step until its tests pass. Then answer the question out loud, as you would to a colleague or an interviewer. Take three or four minutes, then open the model answer to compare.

> How does Raft make sure there's never more than one leader at a time?

??? note "Model answer"
    1. **Strictly, it guarantees at most one leader per term,** not per
       instant. An old leader can still believe it leads until it hears
       of a newer term.
    2. **One vote per node per term,** saved to disk before replying, and a
       majority needed to win. Two majorities of the same cluster always
       share a node, and that node voted once.
    3. **Terms only grow.** Every message carries one. Seeing a larger term
       makes any node a follower immediately, so a deposed leader steps
       down at its first contact.
    4. **The old leader can't do harm meanwhile:** it can't commit anything.
       Committing needs a majority to accept its entries, and the majority
       has moved to a higher term.
    5. **Randomized election timeouts** make split votes rare, so a new
       leader is usually chosen within one timeout.

## Wrap-up

Next: [Day 51 · Raft, part 2: log replication](day-51.md), which carries on from here.
