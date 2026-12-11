# Day 47 · Partitioning and consistent hashing

One Postgres primary takes every `payd` write. When it can't keep up,
the data has to be split across machines, each owning a part: that's
partitioning, or sharding. Today is about how to decide which machine
owns a key, and why the obvious answer, `hash(key) % N`, falls apart the
day you add a machine.

| | Session | What you do |
|---|---|---|
| S1 | [Learn](#s1-learn) | Why partition, and how. `hash % N` and the reshuffle. The hash ring and virtual nodes |
| S2 | [Build](#s2-build) | Sharding merchants across replicas |
| S3 | [Finish and explain](#s3-finish-and-explain) | Get today's tests green, then answer one question out loud |

**By the end of today** `internal/shard` assigns each merchant to a replica
with a consistent-hash ring. The ring moves only about 1/N of the merchants
when a replica joins. And you can sketch it on a whiteboard.

| C++ you know | Go you'll use today |
|---|---|
| `std::lower_bound` on a sorted `std::vector` | `slices.BinarySearchFunc` |
| A comparator returning `a < b` | `cmp.Compare` and `cmp.Or`, which compose three-way comparisons |
| `std::hash<std::string>` (varies by implementation) | `hash/fnv`, the same output on every machine and every run |

---

## S1 · Learn {#s1-learn}

20 minutes. Read, and run the snippets that look surprising.

### Why partition, and how

Replication (Day 44) copies all the data to more machines: it scales
reads and survives failures, but every replica still takes every write.
**Partitioning** gives each machine a slice of the data, so writes scale
too. Most large systems do both: each partition is replicated.

Two ways to split:

- **By range:** merchants A to F on one node, G to M on the next.
  Range scans stay on one node, but load follows the keys: if new
  merchants all start with `m_2026`, one node takes every new write.
  Bigtable, HBase and CockroachDB split ranges automatically when they
  grow.
- **By hash:** hash the key and place it by the hash. Load spreads
  evenly. Range scans across keys hit every node. Cassandra, DynamoDB
  and Redis Cluster do this.

`payd` partitions by merchant ID, by hash: every request carries the
merchant, and nothing scans across merchants.

### `hash % N` and the reshuffle

The obvious placement is `hash(key) % N`. It's even and it's one line.
Then you add a fifth node to four, and `% 4` becomes `% 5`: a key stays
put only if both remainders agree, which is about 1 in 5. **80% of the
data moves**, all at once, while every cache keyed by node goes cold.

!!! example "Try it: how many keys move?"
    Adding a fifth node, with `hash % N` and with a ring of 100 virtual
    nodes each. Press **Run**, then try one virtual node per node.

    ```go title="examples/tryit/day47-rehash/main.go"
    --8<-- "examples/tryit/day47-rehash/main.go"
    ```

### The hash ring and virtual nodes

<div class="illo" data-illo="hash-ring"></div>

**Consistent hashing** (Karger et al., 1997, and Amazon's Dynamo) puts nodes
and keys on the same circle of hash values. A key belongs to the first node
point clockwise from it. A new node lands at some points on the circle, and
takes over only the arcs just before them. That's about 1/N of the keys, all
from its neighbours. Removing a node hands its arcs to the next points
along.

With one point per node, the arcs are wildly uneven: one node might own
40% of the circle. So each node gets many points, **virtual nodes**
(100 to 200 is typical), and the law of large numbers evens them out. A
bigger machine can take more virtual nodes than a small one.

Two details that bite in practice:

- **The hash must be stable** across machines and restarts. Go's
  `hash/maphash` has a random seed per process. That's what you want for a
  hash table, and wrong for placement. FNV is stable, but similar inputs
  (`payd-1#0`, `payd-1#1`) give similar outputs, so add a mixing step (a
  "finalizer" such as splitmix64's).
- **Replicas come from walking further:** the next N distinct nodes
  clockwise form the key's **preference list**, which Day 49's quorum
  writes to.

!!! info "Alternatives"
    **Rendezvous hashing** scores every node for a key and picks the
    highest: no ring, same 1/N movement, O(N) per lookup. **Jump consistent
    hash** is a few lines with perfect balance but only supports adding or
    removing the last bucket. Many systems instead fix the number of
    partitions up front (Kafka, Elasticsearch, Redis Cluster's 16384 slots)
    and move whole partitions between nodes.

---

## S2 · Build {#s2-build}

20 minutes.

### Start

```sh
cd ~/code/payd
course sync 47 .
go test -run 'Ring|Adding|Owners' ./internal/shard
```

This syncs the tests for Days 47 to 49: `internal/shard` (today and
tomorrow) and `internal/quorum` (Day 49). `quorum` won't build until then,
and `shard`'s move tests need tomorrow's types. Stub them (`type Move
struct{}` and friends, with the signatures from Day 48) if you want the
package to compile today, or wait. If Day 46 isn't finished,
`course checkpoint 46 .` restores it.

### The API to implement

```go
// internal/shard
func Hash(s string) uint64
func NewRing(vnodes int) *Ring
func (r *Ring) Add(node string)
func (r *Ring) Remove(node string)
func (r *Ring) Nodes() []string
func (r *Ring) Owner(key string) string
func (r *Ring) Owners(key string, n int) []string
```

### Sharding merchants across replicas {#s2-sharding-merchants}

Write `internal/shard/ring.go`.

- **`Hash`** is FNV-1a 64 followed by a finalizer, so every replica
  computes the same ring.
- **`Add`** places `vnodes` points for the node (hash `node#i`) and keeps
  the points sorted. Adding a node twice changes nothing. Break ties
  between equal hashes by node name, so every replica sorts identically
  whatever order nodes were added in.
- **`Owners(key, n)`** binary-searches for the first point at or after the
  key's hash, wraps around the end, and collects up to `n` **distinct**
  nodes. `Owner` is `Owners(key, 1)`. An empty ring returns `""`.
- **Safe for concurrent use:** lookups take a read lock, `Add` and
  `Remove` a write lock.

The tests check three things:

- Two replicas that build the ring in different orders agree on every key.
- 20,000 merchants spread within 20% of even over five nodes.
- Adding a node moves keys only to the new node, about a fifth of them.

```sh
go test -race -run 'Ring|Adding|Owners' ./internal/shard
```

---

## S3 · Finish and explain {#s3-finish-and-explain}

20 minutes.

Finish today's build step until its tests pass. Then answer the question out loud, as you would to a colleague or an interviewer. Take three or four minutes, then open the model answer to compare.

> You're sharding a cache across 10 servers by `hash(key) % 10`. What
> happens when you add an 11th, and what would you do instead?

??? note "Model answer"
    1. **Almost everything moves.** A key stays only if `h % 10 == h % 11`,
       roughly 1 in 11, so over 90% of keys land on a different server and
       miss. The backing store takes the full load at once.
    2. **Consistent hashing:** servers and keys on one hash ring. A key
       belongs to the next server clockwise. A new server takes only the
       arcs in front of its points, about 1/11 of the keys.
    3. **Virtual nodes** (100 or more points per server) even out the arcs
       and let bigger servers take a bigger share.
    4. **Stable hash:** the same function on every client and every
       restart, so they all agree.
    5. **Alternatives:** rendezvous hashing, or a fixed number of slots
       assigned to servers (Redis Cluster's 16384), moving whole slots.

## Wrap-up

Next: [Day 48 · Rebalancing and hot keys](day-48.md), which carries on from here.
