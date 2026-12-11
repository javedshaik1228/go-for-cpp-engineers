# Day 48 · Rebalancing and hot keys

Yesterday's ring says which replica should own a merchant. When a replica
joins, some merchants change owners, and their data has to get there while
`payd` keeps taking payments for them. Today you move a shard without
downtime and without losing a write. Then you look at the other way
partitioning goes wrong: one merchant hot enough to swamp its node.

| | Session | What you do |
|---|---|---|
| S1 | [Learn](#s1-learn) | Moving data while it serves. The race that loses a write. Hot keys |
| S2 | [Build](#s2-build) | Moving a shard while it serves traffic |
| S3 | [Finish and explain](#s3-finish-and-explain) | Get today's tests green, then answer one question out loud |

**By the end of today** `shard.Move` gives a shard to a new node in three
phases while writers keep writing, with the race detector watching. And you
can explain what makes the copy safe.

| C++ you know | Go you'll use today |
|---|---|
| Double-buffering with a pointer swap | Dual writes, then a phase change under a write lock |
| `std::map::try_emplace` (insert only if absent) | `PutIfAbsent`, the operation that makes the copy safe |
| `std::shared_mutex` (writers exclusive) | `sync.RWMutex`: reads share, phase changes and dual writes don't |

---

## S1 · Learn {#s1-learn}

20 minutes. Read, and run the snippets that look surprising.

### Moving data while it serves

<div class="illo" data-illo="shard-move"></div>

Stopping writes for a shard while you copy it is simple and, for a
payments API, unacceptable. The standard online move has three phases,
used in every system from Vitess to DynamoDB's partition splits:

1. **Serving.** The old node owns the shard.
2. **Copying.** Turn on **dual writes**: every write goes to both nodes.
   Then **backfill**: copy every key that existed before dual writes
   started. Reads still come from the old node, which has everything.
3. **Moved.** Once the backfill is done, the new node has every old key
   and every write since. Switch reads and writes to it, and later delete
   the old copy.

The order matters. If you copied first and turned on dual writes after,
writes during the copy would be lost. Dual writes first means anything
the copy misses, a write catches.

### The race that loses a write

There's still a race inside phase 2. The copy reads `m_42 = v1` from the
old node. Meanwhile a writer dual-writes `v2` to both nodes. Then the
copy writes its `v1` to the new node, over the newer `v2`. After cutover,
`m_42` has gone back in time.

The fix is one operation: the copy writes with **put-if-absent**. If a
dual write already put a value there, it's at least as new as anything
the copy read, so the copy leaves it alone. Two smaller rules complete
it:

- **Dual writes to one key must not interleave.** Writer A writes `v2` to
  old, writer B writes `v3` to both, then A writes `v2` to new: the nodes
  now disagree. Hold one lock across both writes (or a lock per key).
- **Deletes need care.** A delete during the copy plus a put-if-absent
  copy of the old value resurrects the key. Real systems write a
  **tombstone** (a "deleted" marker with a version) instead of removing.
  Today's store has no deletes.

Production systems replace put-if-absent with **version comparison**. Each
value carries a version: Day 45's HLC timestamp, or a database LSN. The copy
writes only if its version is newer.

### Hot keys

Hashing spreads keys evenly, not load. If one merchant does half of all
payments on a sale day, its node takes half the traffic whatever the ring
says. Options, cheapest first:

- **Cache reads** of the hot key in front of the node, with request
  coalescing (Day 20's `singleflight`) so a thousand concurrent misses
  make one backend call.
- **Split the key:** store `m_42#0` to `m_42#7` on different nodes and
  spread writes across them. Reads combine the parts. A balance counter
  split this way is a classic: sum the parts to read it.
- **Give the hot key its own node,** moving it like any shard.

You can't fix a hot key you can't see. Count requests per key, and alert on
any key above a share of traffic. A count-min sketch keeps approximate
counts for millions of keys in a few kilobytes.

---

## S2 · Build {#s2-build}

20 minutes.

You synced the tests for this stretch on [Day 47](day-47.md#s2-build). If Day 47 isn't green yet, finish it first.

### The API to implement

```go
// internal/shard
type Store interface {
    Get(key string) (string, bool)
    Put(key, value string)
    PutIfAbsent(key, value string) bool
    Keys() []string // sorted
}
func NewMemStore() *MemStore

type Phase int // Serving, Copying, Moved
var ErrNotCopied error

func NewMove(from, to Store) *Move
func (m *Move) Phase() Phase
func (m *Move) Get(key string) (string, bool)
func (m *Move) Put(key, value string)
func (m *Move) Copy(ctx context.Context) (int, error)
func (m *Move) Cutover() error
```

### Moving a shard while it serves traffic {#s2-moving-a-shard}

Write `internal/shard/move.go`.

- **`MemStore`** is a map behind a `sync.RWMutex`.
- **`Put`** takes the move's write lock and writes the old node while
  serving, both nodes while copying, the new node once moved. **`Get`**
  reads the old node until the move is done.
- **`Copy`** switches to `Copying` under the lock (that's the moment dual
  writes start), then, without the lock, walks `from.Keys()` and copies
  each with `PutIfAbsent`, checking the context between keys. It returns
  how many keys it copied. Interrupted, it returns the context's error and
  can be called again.
- **`Cutover`** returns `ErrNotCopied` until a `Copy` has finished, then
  switches to `Moved` under the lock.

`TestMoveUnderConcurrentWritesLosesNothing` runs four writers and a
reader across the copy and checks that every key ends at its last
written value. Run it with `-race` and a few `-count`s: a version that
copies with `Put` passes sometimes and fails sometimes.

```sh
go test -race -count=5 -run Move ./internal/shard
```

---

## S3 · Finish and explain {#s3-finish-and-explain}

20 minutes.

Finish today's build step until its tests pass. Then answer the question out loud, as you would to a colleague or an interviewer. Take three or four minutes, then open the model answer to compare.

> You need to move a table to a new database with no downtime. Walk me
> through it.

??? note "Model answer"
    1. **Dual writes first:** the application writes every change to both
       databases (or you stream changes with CDC from the old one's log).
       Reads stay on the old database.
    2. **Then backfill** the rows that existed before, without overwriting
       anything newer: insert-if-absent, or compare versions.
    3. **Check:** compare row counts and checksums by key range. Shadow
       some reads against the new database and log differences.
    4. **Cut over reads,** then stop writing the old database. Keep it for
       a while as the rollback path.
    5. **The traps:** a backfill that overwrites newer dual writes,
       interleaved dual writes to one row, and deletes during the copy
       (use tombstones or versions).

## Wrap-up

Next: [Day 49 · Replication and quorums](day-49.md), which carries on from here.
