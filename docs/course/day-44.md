# Day 44 · Consistency models and read-your-writes

Part 6 starts here: from now on `payd` runs as several replicas, and every
question about it gets harder. Today is about what a reader is promised when
there's more than one copy of the data. It covers the consistency models
interviewers name, and what CAP and PACELC really say. Then you build a read
replica that still shows each client its own writes.

| | Session | What you do |
|---|---|---|
| S1 | [Learn](#s1-learn) | Consistency models, strongest to weakest. CAP and PACELC, read carefully. Session guarantees with a token |
| S2 | [Build](#s2-build) | Read-your-writes with a read replica |
| S3 | [Finish and explain](#s3-finish-and-explain) | Get today's tests green, then answer one question out loud |

**By the end of today** `internal/replica` routes each read to the replica
only when it's fresh enough for that reader. And you can place any
database's guarantees on the spectrum from linearizable to eventual.

| C++ you know | Go you'll use today |
|---|---|
| `std::memory_order_seq_cst` vs `relaxed` | Linearizable vs eventual: the same spectrum, across machines instead of cores |
| A sequence number in a lock-free ring buffer | `LSN`, the position of a write in the primary's change log |
| `std::shared_mutex` | `sync.RWMutex`: many concurrent readers of the replica, one applier |

---

## S1 · Learn {#s1-learn}

20 minutes. Read, and run the snippets that look surprising.

### Consistency models, strongest to weakest

You know this ladder already, from memory orders. A multicore CPU is a
small distributed system: each core has its own cache, and
`std::memory_order` says what one thread may observe of another's writes.
Replicated databases have the same ladder, with milliseconds instead of
nanoseconds:

| Model | What a reader is promised | Who offers it |
|---|---|---|
| **Linearizable** | Every operation appears to happen at one instant between its call and its return, in an order consistent with real time. Once a write returns, every later read sees it. | etcd, ZooKeeper writes, Spanner, a single Postgres primary |
| **Sequential** | One total order that respects each client's own order, but not real time | ZooKeeper reads from followers |
| **Causal** | If B could have seen A, everyone sees A before B. Unrelated writes may appear in any order | MongoDB causal sessions, COPS |
| **Read-your-writes, monotonic reads** | A client sees its own writes, and never goes back in time. Nothing about other clients. | What we build today |
| **Eventual** | If writes stop, replicas converge. Until then, anything. | DNS, Dynamo-style stores with R + W ≤ N |

Linearizable is `seq_cst` on a single object. Eventual is `relaxed`.
Strength costs latency. A linearizable read must either go to the leader or
prove that no newer write exists. That takes a round trip to a majority.
That cost is the whole reason weaker models exist.

!!! warning "Serializable is not linearizable"
    Serializable is about **transactions**: the result equals some serial
    order of them, not necessarily the real-time order. Linearizable is
    about **single objects** and real time. "Strict serializable" means
    both. Mixing the two words up is a common interview slip.

### CAP and PACELC, read carefully

CAP says: when the network **partitions**, a replicated system must choose
between **consistency** (linearizability) and **availability** (every
non-failed node answers). It's not "pick two of three": partitions aren't
optional, so the only choice is what to do during one.

- A **CP** system refuses requests on the minority side. etcd's minority
  can't elect a leader, so its writes fail.
- An **AP** system answers on both sides and reconciles later. Two
  replicas of a shopping cart accept adds independently.

CAP says nothing about the 99.9% of the time when there's no partition.
**PACELC** fills that in: if **P**artitioned, choose **A** or **C**.
**E**lse, choose **L**atency or **C**onsistency. A synchronous replica
costs latency on every write even on a perfect network.

Where `payd` sits: the ledger must never let two replicas both approve the
last 100 of a balance. So it's CP, and lives on a single Postgres primary.
The merchant cache is AP: a stale merchant name for a minute harms nobody.
Real systems pick per piece of data, not per system.

### Session guarantees with a token

<div class="illo" data-illo="replica-lag"></div>

Most products don't need linearizability. They need a user who just
captured a payment not to refresh and see it pending. That's a
**session guarantee**, and it's cheap:

1. Every write on the primary gets a **log sequence number** (LSN): its
   position in the change log that replicas apply in order. Postgres calls
   this `pg_current_wal_lsn()`. MySQL has GTIDs.
2. The write returns the LSN to the client, as a header or a cookie.
3. The client sends it back with its next read. If the replica has
   applied at least that LSN, the replica answers. Otherwise the primary
   does (or the read waits briefly for the replica).

Clients without a token read the replica and accept the lag. The primary
carries only the reads that need it, which is what read replicas are for.
**Monotonic reads**, never seeing time go backwards, come from the same
token: send the highest LSN you've seen, not just your own writes.

!!! tip "Interview phrasing"
    "We replicate asynchronously for read scaling, so replicas lag by tens
    of milliseconds. Users get read-your-writes through an LSN token on
    their session. Everyone else accepts eventual consistency." That one
    sentence shows you know the model, the mechanism and the trade.

---

## S2 · Build {#s2-build}

20 minutes.

### Start

```sh
cd ~/code/payd
course sync 44 .
go test ./internal/replica
```

This syncs the tests for the whole milestone, Days 44 to 46:
`internal/replica`, `internal/hlc`, `internal/lease` and a new test in
`internal/app`. Only today's package builds yet: `internal/hlc` and
`internal/lease` arrive on Days 45 and 46, and `internal/app` needs the
lease. Run each day's own packages. If Day 43 isn't finished,
`course checkpoint 43 .` restores it. Commit first: it overwrites files.

### The API to implement

```go
// internal/replica
type LSN uint64
type Change struct {
    LSN   LSN
    Key   string
    Value string
}

func NewPrimary() *Primary
func (p *Primary) Put(key, value string) LSN
func (p *Primary) Get(key string) (string, bool)
func (p *Primary) Since(lsn LSN) []Change

var ErrGap error
func NewReplica() *Replica
func (r *Replica) Apply(changes []Change) error
func (r *Replica) Applied() LSN
func (r *Replica) Get(key string) (string, bool)

type Source int // FromReplica, FromPrimary
type Router struct {
    Primary *Primary
    Replica *Replica
}
func (r *Router) Get(key string, after LSN) (string, bool, Source)

func Follow(ctx context.Context, p *Primary, r *Replica, interval time.Duration) error
```

### Read-your-writes with a read replica {#s2-read-your-writes}

Write `internal/replica/replica.go`. The rules the tests check:

- **The primary numbers writes from 1** and keeps the change log.
  `Since(lsn)` returns a **copy** of the changes after `lsn`, so a caller
  can't edit the log through it (Day 4's aliasing, again).
- **The replica applies in order.** Changes at or below `Applied` are
  skipped, so replaying a batch is harmless. A change that skips an LSN
  stops the batch with an error wrapping `ErrGap`, and keeps what came
  before it. Nothing would ever fill a hole in the log.
- **The router** reads from the replica when `Replica.Applied() >= after`,
  and from the primary otherwise. It's safe to check and then read
  without a lock held across both, because the replica only moves
  forward.
- **`Follow`** ships `Since(Applied())` to the replica on a ticker until
  the context ends, and returns the context's error. The test runs it in
  a `synctest` bubble and checks that a change arrives after one interval
  and not before.

```sh
go test -race ./internal/replica
```

---

## S3 · Finish and explain {#s3-finish-and-explain}

20 minutes.

Finish today's build step until its tests pass. Then answer the question out loud, as you would to a colleague or an interviewer. Take three or four minutes, then open the model answer to compare.

> A user updates their profile and the page reloads showing the old
> value. The service reads from replicas. What's happening, and what are
> your options?

??? note "Model answer"
    1. **Replication lag.** The write went to the primary. The reload read a
       replica that hadn't applied it yet. Asynchronous replication makes
       that window normal, usually milliseconds, sometimes seconds.
    2. **Read-your-writes with a token:** return the write's LSN, and send
       it with later reads. Serve those reads from a replica only once it
       has applied that LSN. Cheap, and only this user pays.
    3. **Simpler variants:** read from the primary for a few seconds after
       a user writes (sticky by time), or pin the user's session to the
       primary. Both cost more primary load and are approximate.
    4. **Synchronous replication** fixes it for everyone, at the price of
       write latency and availability when a replica is slow: PACELC's
       latency-versus-consistency choice.
    5. **Say what you're not promising:** other users can still see the old
       value briefly. If that matters, the data needs linearizable reads.

## Wrap-up

Next: [Day 45 · Time and order](day-45.md), which carries on from here.
