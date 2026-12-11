# Day 49 · Replication and quorums

Each shard needs copies on more than one node, or a node's failure loses its
merchants. Today is the Dynamo approach. There's no leader, and each key
goes to N replicas. W of them acknowledge a write, and R answer a read. Pick
R and W well and reads see the latest write with replicas down.

| | Session | What you do |
|---|---|---|
| S1 | [Learn](#s1-learn) | Leaders or no leader. N, R and W. Conflicts, read repair and anti-entropy |
| S2 | [Build](#s2-build) | A replicated key-value store with read repair |
| S3 | [Finish and explain](#s3-finish-and-explain) | Get the milestone's tests green, then the interview drill |

**By the end of today** `internal/quorum` writes to and reads from a quorum
of replicas in parallel. It resolves versions with Day 45's hybrid clock,
and repairs stale replicas as it reads.

| C++ you know | Go you'll use today |
|---|---|
| `std::async` per replica, then `.get()` on each | `wg.Go` per replica writing into its own slice element, then `wg.Wait` |
| Collecting errors in a `std::vector<std::error_code>` | `errors.Join`, which `errors.Is` sees through |
| `operator<` on a version struct | `hlc.Timestamp.Less` |

---

## S1 · Learn {#s1-learn}

20 minutes. Read, and run the snippets that look surprising.

### Leaders or no leader

Two ways to keep copies in step:

- **Single leader.** One replica takes writes and ships its log to
  followers (Postgres, MySQL, Kafka partitions). Simple ordering, but
  writes stop until a new leader is chosen, and choosing one safely needs
  consensus (Days 50 to 52).
- **Leaderless.** The client, or any node acting for it, writes to
  several replicas directly (Dynamo, Cassandra, Riak). No election, no
  failover pause. In exchange, replicas can disagree, and reads must
  reconcile them.

### N, R and W

<div class="illo" data-illo="quorum"></div>

Each key lives on **N** replicas (its preference list from Day 47's
ring). A write goes to all N and succeeds once **W** acknowledge. A read
asks all N and answers once **R** respond, taking the newest version.

If **R + W > N**, every read set overlaps every write set in at least one
replica, so a read sees the latest acknowledged write. With N = 3, W = 2
and R = 2, one replica can be down for both reads and writes.

- `W = N, R = 1`: fast reads, but a single slow replica blocks writes.
- `W = 1, R = N`: the reverse.
- `R + W ≤ N`: faster and more available, and reads can miss writes.

!!! example "Try it: enumerate the overlaps"
    Every write set against every read set for N = 3. Press **Run**, then
    try N = 5.

    ```go title="examples/tryit/day49-quorums/main.go"
    --8<-- "examples/tryit/day49-quorums/main.go"
    ```

!!! warning "Quorums aren't linearizable by themselves"
    R + W > N isn't the whole story. A write that reached only one replica
    before failing can be seen by one read and not the next. Concurrent
    writes need a rule to pick a winner. And **sloppy quorums** (writing to
    any N reachable nodes during a partition, with hinted handoff later)
    give up the overlap entirely. Cassandra's QUORUM reads and writes are
    usually good enough, not a guarantee.

### Conflicts, read repair and anti-entropy

Replicas that missed writes, or took concurrent ones, hold different
versions. Three mechanisms bring them back together:

- **A rule to pick the winner.** **Last writer wins** by timestamp is the
  simplest, and with Day 45's HLC the timestamp respects causality. It
  silently drops one of two truly concurrent writes. When that's not
  acceptable, keep both (vector clocks) and merge in the application, or
  use a CRDT, a data type whose concurrent updates always merge.
- **Read repair.** A read that sees a stale replica writes the newest
  version back to it. Hot keys heal themselves.
- **Anti-entropy.** A background process compares replicas and copies
  what's missing. Comparing Merkle trees (hashes of key ranges, hashed
  again up to a root) finds the differences without sending every key.

---

## S2 · Build {#s2-build}

20 minutes.

You synced the tests for this stretch on [Day 47](day-47.md#s2-build). If Day 48 isn't green yet, finish it first.

### The API to implement

```go
// internal/quorum
type Versioned struct {
    Value   string
    Version hlc.Timestamp
}
type Replica interface {
    Get(ctx context.Context, key string) (v Versioned, ok bool, err error)
    Put(ctx context.Context, key string, v Versioned) error
}
var ErrDown, ErrNoQuorum error

func NewMemReplica() *MemReplica
func (r *MemReplica) SetDown(down bool)

func New(replicas []Replica, w, r int, clock *hlc.Clock) (*Store, error)
func (s *Store) Strong() bool
func (s *Store) Put(ctx context.Context, key, value string) error
func (s *Store) Get(ctx context.Context, key string) (string, bool, error)
```

### A replicated key-value store with read repair {#s2-replicated-store}

Write `internal/quorum/quorum.go`.

- **`MemReplica`** returns `ErrDown` while down, and its `Put` keeps the
  newer version: a late, older write never replaces a newer one.
- **`New`** refuses W or R outside 1 to N. `Strong` reports R + W > N.
- **`Put`** stamps the value with `clock.Now()`, writes every replica in
  parallel, and waits for all of them. When fewer than W succeeded, it fails
  with an error wrapping `ErrNoQuorum` and the replicas' errors (with
  `errors.Join`). Each goroutine writes only its own slice element, so
  there's nothing to lock.
- **`Get`** asks every replica in parallel, and needs R answers. (A replica
  with no value still answers.) It returns the newest version, and writes it
  back to every replica that answered with something older or nothing. Then
  it calls `clock.Update` with the version it read, so this node's next
  write is newer still.

Waiting for every replica keeps the code simple and leaks no goroutines.
A production store returns as soon as W or R have answered and lets the
rest finish in the background, bounded by the context.

```sh
go test -race ./internal/quorum
go test -race ./...   # the whole milestone
```

---

## S3 · Finish and explain {#s3-finish-and-explain}

20 minutes.

Finish today's build step until its tests pass. Then answer the question out loud, as you would to a colleague or an interviewer. Take three or four minutes, then open the model answer to compare.

> Design a key-value store that stays available when a server dies. How
> is data placed, replicated and kept consistent?

??? note "Model answer"
    **What's being tested.** The Dynamo design as a set of choices, each
    with its trade-off, rather than a list of buzzwords.

    **Senior-level outline.**

    1. **Placement:** consistent hashing with virtual nodes, so adding a
       server moves about 1/N of the keys. Each key's N replicas are the
       next N distinct servers on the ring.
    2. **Replication:** leaderless. Writes go to all N and succeed at W,
       reads ask all N and answer at R. With N = 3, W = 2, R = 2 every read
       overlaps the last write and one server can be down.
    3. **Versions:** each write carries a hybrid logical clock timestamp.
       The newest wins (last writer wins). If losing a concurrent write is
       unacceptable, keep siblings with vector clocks and merge, or use
       CRDTs.
    4. **Repair:** read repair fixes stale replicas on the read path. A
       background anti-entropy job compares Merkle trees to fix the rest.
       Hinted handoff holds writes for a down node and replays them.
    5. **Membership and failure detection:** gossip (Day 56) so every node
       knows the ring without a coordinator.
    6. **What it doesn't give you:** linearizability, or transactions
       across keys. Balances that must never go negative belong in a
       consensus-backed or single-leader store.

    **Follow-ups to expect.** "What does R = 1, W = N buy you?" (fast
    reads, fragile writes). "What happens during a partition?" (sloppy
    quorum and hinted handoff if you choose availability).

## Wrap-up

The second milestone is done: merchants spread across replicas, shards
that move without downtime, and a store that survives a replica's loss.

Next: [Day 50 · Raft, part 1](day-50.md).
