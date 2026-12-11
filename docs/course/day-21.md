# Day 21 · Locks in practice

Today the merchant directory puts the cache to work, and you meet the lock mistakes that pass review and fail in production.

| | Session | What you do |
|---|---|---|
| S1 | [Learn](#s1-learn) | Never call user code under your lock. The race the detector caught. Comparing secrets |
| S2 | [Build](#s2-build) | The merchant directory |
| S3 | [Finish and explain](#s3-finish-and-explain) | Get today's tests green, then answer one question out loud |

**By the end of today** `go test -race ./...` is green, and 100 concurrent
misses cost one load. You've measured one lock against 32 shards on your own
machine. And you can design a cache for a hot read path out loud, stampede
protection included.

---

## S1 · Learn {#s1-learn}

20 minutes. Read, and run the snippets that look surprising.

### Never call user code under your lock

`onEvict` is user code. If `Set` called it while holding `c.mu` and the
callback touched the cache (`Len`, `Set`, a metric that reads it), it would
deadlock on the non-reentrant mutex. Even when it doesn't, a slow callback
(logging, a network call) stalls every other caller. So `Set` removes the
victim under the lock, unlocks, and only then calls `onEvict`.
`TestLRUEvictCallbackCanUseTheCache` calls `Len` from the callback. If `Set`
still holds the lock, the callback deadlocks, and the test fails after two
seconds. (It runs the evicting `Set` on another goroutine, so it can time
out.) `Delete` doesn't call `onEvict`: the caller already knows what it
removed.

The trade-off: the callback runs after the entry is gone, and possibly after
a concurrent `Set` has re-added the same key. Document that.

### The race the detector caught

The first version of `LRU.Get` in the reference solution ended like this:

```go
c.ll.MoveToFront(el)
c.mu.Unlock()
return e.val, true // reads the entry after unlocking
```

It looks harmless: `e` came from the map under the lock, and the element is
still in the list. But `Set` updates existing entries in place
(`e.val, e.expires = v, expires`) under the lock, so the read after `Unlock`
and a concurrent `Set`'s write have no happens-before edge between them.
That's a data race, and for a string or a multi-word struct `V`, a torn
read. `TestLRUConcurrentUse` caught it on the first `-race` run. The fix is
to copy while holding the lock:

```go
v := e.val
c.mu.Unlock()
return v, true
```

A lock protects data, not code. Anything you reach through the guarded
structure is protected only while you hold the lock. The rule is the same in
C++. The habit worth keeping is running the concurrent test under `-race`
from the first commit.

### Comparing secrets

`Authenticate` hashes the presented API key with SHA-256, and finds the
merchant by hash. Then it compares hashes with `subtle.ConstantTimeCompare`,
whose running time doesn't depend on where the first differing byte is. `==`
and `bytes.Equal` can return early, which leaks how many leading bytes
matched to anyone who can time enough requests. The lookup already went by
hash, so here the compare is belt and braces, but the rule stays simple: no
code path compares secrets with `==`. A plain SHA-256 suits API keys because
they're long and random. Passwords need a slow KDF such as Argon2, because
guessing them is cheap.

---

## S2 · Build {#s2-build}

20 minutes.

You synced the tests for this stretch on [Day 19](day-19.md#s2-build). If Day 20 isn't green yet, finish it first.

### The merchant directory {#s5-the-merchant-directory}

Write `internal/merchant/merchant.go`: the types, `HashKey`, `MemSource`
with an `RWMutex` and two maps, and `Directory` with two `Loader`s, one
keyed by ID and one by the hex-encoded key hash. `Authenticate` turns
"not found" into `ErrUnauthorized`, so a caller can't probe which keys
exist.

```sh
go test -race ./...
golangci-lint run
```

**Stretch.** Add hit and miss counters to `Sharded` as `atomic.Int64`s, one
padded struct per shard, and benchmark with and without the padding. Or add
`GetStale` to `Loader`: serve an expired value immediately while one
singleflight load refreshes it in the background. There are no course tests
for either: write the test first.

??? example "Today's tests"

    === "cache_test.go"

        ```go
        --8<-- "solutions/day21/internal/cache/cache_test.go"
        ```

    === "merchant_test.go"

        ```go
        --8<-- "solutions/day21/internal/merchant/merchant_test.go"
        ```

??? tip "Hint 1: the list and the map"
    List elements hold a `*entry[K, V]` with the key, the value and the
    expiry. The key is there so eviction from the back can remove the map
    entry too. The map is `map[K]*list.Element`. `Get` calls
    `c.ll.MoveToFront(el)`. A new `Set` calls `c.ll.PushFront`, then removes
    `c.ll.Back()` if `Len` exceeds the capacity. Read the entry back with
    `el.Value.(*entry[K, V])`.

??? tip "Hint 2: evicting outside the lock"
    In `Set`, keep the victim's `*entry` in a local, remove it from the list
    and the map under the lock, `Unlock`, then call
    `onEvict(victim.key, victim.val)`. Expiry in `Get` works the same way. And copy `e.val` into
    a local **before** unlocking in `Get` (S2 has the story).

??? tip "Hint 3: the loader"
    Return on a cache hit. On a miss, compute `loadCtx :=
    context.WithoutCancel(ctx)` and call `l.group.DoChan(key, ...)` with a
    function that loads with `loadCtx` and calls `l.cache.Set` on success.
    Then `select` on the returned channel and `ctx.Done()`, and convert with
    `r.Val.(V)`. `Forget` removes the entry from the cache and calls
    `l.group.Forget`.

??? tip "Hint 4: shards and API keys"
    Round up with `for n < shards { n <<= 1 }`, keep `mask = n - 1`, pick a
    shard with `maphash.String(s.seed, key) & s.mask`, and make the seed once
    with `maphash.MakeSeed()`. In `Directory`, the key-hash loader's cache key
    is `hex.EncodeToString(h[:])`, and its load function decodes it back into
    a `[32]byte` with `hex.Decode`.

??? success "Reference solution"

    === "lru.go"

        ```go
        --8<-- "solutions/day21/internal/cache/lru.go"
        ```

    === "loader.go"

        ```go
        --8<-- "solutions/day21/internal/cache/loader.go"
        ```

    === "merchant.go"

        ```go
        --8<-- "solutions/day21/internal/merchant/merchant.go"
        ```

Commit when it's green:

```sh
git add -A && git commit -m "Day 19: LRU cache, singleflight loader, merchant directory"
```

---

---

## S3 · Finish and explain {#s3-finish-and-explain}

20 minutes.

Finish today's build step until its tests pass. Then answer the question out loud, as you would to a colleague or an interviewer. Take three or four minutes, then open the model answer to compare.

> Design a thread-safe LRU cache with TTL for a hot read path. How do you
> stop a stampede on the source when a popular key expires?

??? note "Model answer"
    **What's being tested.** Data-structure fluency under concurrency, lock
    design trade-offs, and whether you think about the source behind the
    cache and not only the cache.

    **Senior-level outline.**

    1. **Structure.** A hash map from key to list node, plus a doubly linked
       list in recency order: O(1) get, set and evict. In Go,
       `container/list` plus `map[K]*list.Element`, the node holding key,
       value and expiry.
    2. **Locking.** `Get` reorders the list, so a plain `Mutex`, not an
       `RWMutex`. Keep critical sections short: no I/O, no callbacks, and
       copy values out before unlocking. Under contention, shard by a seeded
       hash into N independent LRUs and accept approximate global LRU order.
       Lock-free or batched-update designs exist, but they cost complexity:
       measure first.
    3. **TTL.** An expiry per entry, checked lazily on `Get`, optionally a
       background sweeper to reclaim memory. Monotonic time. `Set` resets the
       TTL.
    4. **Eviction callbacks run outside the lock**, or a callback that
       touches the cache deadlocks it.
    5. **Memory bound.** Entries are easy to count. Variable-size values
       need a cost per entry and a byte budget.
    6. **Stampede protection.** singleflight per key. The shared load
       detached from any one caller's cancellation (`WithoutCancel`) with its
       own timeout, each caller waiting with its own `ctx`.
       Stale-while-revalidate (serve the expired value, refresh in the
       background). TTL jitter so keys loaded together don't expire together.
       singleflight is per process, so coalescing across instances needs a
       distributed lock or a guard in Redis (Day 32).
    7. **Testing.** A `-race` hammer test, synctest for TTLs, a stampede test
       that counts loads, and a callback test that would deadlock.

    **Follow-ups to expect.**

    - *"Why not `sync.Map`?"* It's tuned for keys written once and read many
      times, or for goroutines working on disjoint key sets. It has no
      eviction, no TTL and no bound.
    - *"How would you know the lock is the bottleneck?"* A `RunParallel`
      benchmark at increasing `-cpu`, and the mutex profile in production
      (Day 41).
    - *"How do you bound memory?"* Capacity in entries, or a byte budget.
      `GOMEMLIMIT` is a backstop for the GC, not a cache policy.
    - *"Do you cache errors?"* Not by default. Negative caching of
      "not found" with a short TTL protects the source from repeated misses,
      at the cost of a delay for newly created keys.

    **C++ comparison worth saying.** It's the same structure as a
    `std::list` plus `std::unordered_map<K, list::iterator>` LRU, with
    `splice` to move a node to the front. The toolbox differs: with no
    `memory_order` and nothing below sequentially consistent atomics, Go code
    reaches for mutexes and sharding first, and the race detector checks the
    result.

    **Where it comes up.** It's the live-coding item on the
    [interview checklist](../interview/index.md) (thread-safe LRU/TTL cache,
    token-bucket rate limiter, singleflight), and a common senior Go
    live-coding round. Fintech and trading teams such as PayPay and
    OneBullEx list this day among their priorities in
    [target companies](../interview/companies.md).

---

## Wrap-up

**Interview checklist items covered today:** live-coding concurrency under
`go test -race`: the LRU/TTL cache and the singleflight loader (the
token-bucket rate limiter is Day 22). See the
[interview checklist](../interview/index.md).

**Further reading** (all free and official):

- [The Go memory model](https://go.dev/ref/mem), especially the sections on
  races and atomics
- [`sync` package docs](https://pkg.go.dev/sync) and
  [`sync/atomic` package docs](https://pkg.go.dev/sync/atomic)
- [`singleflight` package docs](https://pkg.go.dev/golang.org/x/sync/singleflight)
- [`container/list`](https://pkg.go.dev/container/list) and
  [`hash/maphash`](https://pkg.go.dev/hash/maphash)
- [`crypto/subtle`](https://pkg.go.dev/crypto/subtle)

**New rows for the [C++ → Go reference](../reference/index.md):**
`std::mutex` → `sync.Mutex` (not reentrant, no owner). `std::shared_mutex`
→ `sync.RWMutex`. `std::call_once` → `sync.Once` and `sync.OnceValue`.
`std::atomic<T>` with `memory_order` → `sync/atomic`, sequentially
consistent only. A `std::list` plus `std::unordered_map` LRU →
`container/list` plus a map.
