# Day 56 · Failure detection and membership

Day 47's ring needs to know which replicas exist, and Day 49's quorum
which ones are up. Today each `payd` replica finds the others and notices
when one fails, with no central registry, by gossip: the way Cassandra
and Consul's Serf do it.

| | Session | What you do |
|---|---|---|
| S1 | [Learn](#s1-learn) | Slow or dead? You can't tell. Heartbeats spread by gossip. Restarts and incarnations |
| S2 | [Build](#s2-build) | Heartbeats and a small gossip protocol |
| S3 | [Finish and explain](#s3-finish-and-explain) | Get today's tests green, then answer one question out loud |

**By the end of today** every replica in a simulated cluster learns about
every other within a second or two. All nodes mark a crashed one suspect and
then dead, and take it back when it restarts.

| C++ you know | Go you'll use today |
|---|---|
| A watchdog timer reset by a heartbeat | A member's `Seen` time, moved forward whenever its heartbeat grows |
| `std::shuffle` with a seeded engine | `rng.Shuffle` from `math/rand/v2`, after sorting, since Go's map order is random |
| Comparing `std::tuple`s lexicographically | `cmp.Or(cmp.Compare(a1, b1), cmp.Compare(a2, b2))` |

---

## S1 · Learn {#s1-learn}

20 minutes. Read, and run the snippets that look surprising.

### Slow or dead? You can't tell

In an asynchronous network, a message can take any length of time. So
silence from a node means "dead, or slow, or the network between us is
broken". No amount of waiting tells you which. (Its formal cousin is the FLP
result: no deterministic consensus algorithm can guarantee progress if even
one process may fail silently.)

So a **failure detector** is a guess with a tunable trade-off: a short
timeout notices crashes fast and accuses slow nodes falsely. A long one
is accurate and slow. Two techniques soften it:

- **Suspect before declaring dead.** A missed heartbeat first makes a node
  *suspect*. Only a longer silence makes it *dead*. Systems can route
  around suspects without the expensive reaction (moving its shards) that
  death triggers.
- **Adapt to the network.** The **phi accrual** detector (Cassandra,
  Akka) tracks the distribution of heartbeat intervals and reports a
  suspicion level instead of a yes or no.

### Heartbeats spread by gossip

<div class="illo" data-illo="gossip"></div>

Having every node ping every other is N² messages. **Gossip** scales:

- Each node keeps a table: for every member, its **heartbeat counter**
  and when that counter last grew, on this node's clock.
- Every interval, a node increments its own counter and sends its table
  to a few random members (the **fanout**, typically 2 or 3).
- On receiving a table, it keeps the larger counter for each member, and
  notes that it grew.
- A member whose counter hasn't grown for a while becomes suspect, then
  dead. Dead members stop being gossiped.

News spreads like an epidemic. The informed set roughly doubles each round,
so everyone knows within O(log N) rounds. No single lost message matters,
because the same news comes by many paths. Note what's **not** compared
across nodes: wall clocks. Each node judges silence by its own clock. Only
counters travel.

**SWIM** (used by Consul and memberlist) refines this. A node probes one
random member directly. If it gets no answer, it asks a few others to probe
the member too, so one bad link doesn't make a node look dead.

### Restarts and incarnations

A restarted node starts its heartbeat at zero. Its peers remember it at,
say, 950. They see 1, 2, 3… and ignore them as old news. So the node is
alive, and stays dead in everyone's table. So each run of a node gets an
**incarnation** number, the time it started, and beats compare by
incarnation first, then heartbeat. Cassandra calls it the generation.

Seeds handle the bootstrapping: a new node knows a few seed addresses and
gossips to them until it knows anyone else. `payd` keeps seeds as gossip
candidates forever, so a node that was partitioned and marked everyone
dead can still find its way back.

---

## S2 · Build {#s2-build}

20 minutes.

### Start

```sh
cd ~/code/payd
course sync 56 . deploy
go test ./internal/membership
```

This syncs the tests for Days 56 and 57, `internal/membership` and
`internal/slo`, and `deploy/` in full, which now includes
`deploy/prometheus/slo-rules.yaml` for tomorrow. `slo` won't build until
then. If Day 55 isn't finished, `course checkpoint 55 .` restores it.

### The API to implement

```go
// internal/membership
type State int // Alive, Suspect, Dead
type Beat struct {
    Incarnation int64
    Heartbeat   uint64
}
func (b Beat) Compare(c Beat) int

type Gossip struct {
    From, To string
    Members  map[string]Beat
}
type Transport interface{ Send(g Gossip) }
type Member struct {
    ID    string
    Beat  Beat
    State State
    Seen  time.Time
}
type Config struct {
    ID           string
    Seeds        []string
    Transport    Transport
    Interval     time.Duration // default 100ms
    Fanout       int           // default 2
    SuspectAfter time.Duration // default 10 intervals
    DeadAfter    time.Duration // default 30 intervals
    Seed         uint64
}
func New(cfg Config) *Node
func (n *Node) Deliver(g Gossip)
func (n *Node) Run(ctx context.Context) error
func (n *Node) Members() []Member // sorted by ID
func (n *Node) Alive() []string   // sorted
```

### Heartbeats and a small gossip protocol {#s2-gossip}

Write `internal/membership/membership.go`. One `Run` goroutine handles
incoming gossip and ticks. A mutex guards the table so `Members` can read
it from outside.

- **`New`** puts the node in its own table with incarnation
  `time.Now().UnixNano()`.
- **Merging:** for each member in the gossip, add it if unknown. If its beat
  is newer, take the beat, set `Seen` to now and mark it alive. Skip
  yourself: nobody knows better than you that you're alive.
- **Each tick:** bump your heartbeat. Mark members suspect or dead by how
  long since `Seen`. Build a digest of every non-dead member. Pick
  `Fanout` targets at random from the non-dead members plus the seeds and
  send the digest to each.
- **Deterministic randomness:** sort the target list before shuffling.
  Map iteration order is random in Go, so shuffling an unsorted list
  would make runs differ even with the same seed.

The tests run up to eight nodes in a `synctest` bubble over a network
with 1ms latency, crash and restart nodes, and isolate one. One test
samples every node's table every round for ten seconds and fails on any
false suspicion.

```sh
go test -race ./internal/membership
```

---

## S3 · Finish and explain {#s3-finish-and-explain}

20 minutes.

Finish today's build step until its tests pass. Then answer the question out loud, as you would to a colleague or an interviewer. Take three or four minutes, then open the model answer to compare.

> How does a cluster of a hundred servers know which of them are alive,
> without a central coordinator?

??? note "Model answer"
    1. **Heartbeat counters spread by gossip:** each server increments its
       own counter every interval, and sends its whole table to a couple of
       random peers. They keep the larger counter for each member.
    2. **It scales and survives loss:** news reaches everyone in O(log N)
       rounds, and each server sends a constant number of messages per
       round. Any single message can be lost.
    3. **Detection is a timeout on each server's own clock:** a counter
       that stops growing makes its member suspect, then dead. No clocks
       are compared across servers.
    4. **Restarts need an incarnation** (start time), compared before the
       counter, or a restarted server's low counter is ignored.
    5. **The trade-off is speed versus false positives:** you can't tell
       slow from dead. Use a suspect state, phi accrual, or SWIM's indirect
       probes to cut false accusations.

## Wrap-up

Next: [Day 57 · SLOs, error budgets and tracing across hops](day-57.md), which carries on from here.
