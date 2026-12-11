# Day 20 · singleflight and sharding

Today the cache stops stampeding its loader and stops fighting over one lock: `singleflight` merges duplicate loads, and shards spread the locking. Underneath sits the Go memory model, shorter than C++'s.

| | Session | What you do |
|---|---|---|
| S1 | [Learn](#s1-learn) | The Go memory model. singleflight. Stampedes, and why the load is detached. Lock granularity and sharding. … |
| S2 | [Build](#s2-build) | singleflight and shards |
| S3 | [Finish and explain](#s3-finish-and-explain) | Get today's tests green, then answer one question out loud |

**By the end of today** concurrent misses load once and the cache is sharded, and you can explain a cache stampede.

---

## S1 · Learn {#s1-learn}

20 minutes. Read, and run the snippets that look surprising.

### The Go memory model

- **DRF-SC.** A program without data races behaves as if it ran
  sequentially consistently. That's the same promise C++ makes to race-free
  programs.
- **Synchronizes-before edges** come from:

    - channels: a send before the matching receive completes, and a close before a receive that sees it
    - locks: the nth `Unlock` before the next `Lock`
    - `Once`, `WaitGroup` and atomics
    - the `go` statement, before the goroutine starts.

    A goroutine's exit synchronizes with nothing.

- **A racy program is not undefined behavior in the C++ sense.** A racy read
  of a word-sized location sees some value that was actually written there.
  But values bigger than a word can **tear**. A reader can get a slice
  header's pointer from one write and its length from another. Or an
  interface's type from one write and its data from another. The bounds
  check uses the torn length, so the result is memory corruption or a crash.

The classic broken publication looks the same in both languages:

```go
var cfg *Config
var ready bool

go func() { cfg = load(); ready = true }()
for !ready {
    // A data race. The loop isn't guaranteed to ever see the write, and if
    // it does, it isn't guaranteed to see cfg's write before ready's.
}
use(cfg)
```

The memory model's section on incorrect synchronization uses the same
example. Hand `cfg` over on a channel, guard both with a mutex, or publish
it with an `atomic.Pointer[Config]` and spin on `Load() == nil` if you
really must spin. `-race` flags the plain version as soon as both
goroutines run.

### singleflight

<div class="illo" data-illo="singleflight"></div>

`singleflight` lets one caller per key do the work while duplicates wait for
its result: one database query instead of one per request.

??? info "What's happening"
    ```go
    var g singleflight.Group

    v, err, shared := g.Do("m42", func() (any, error) { return db.Merchant(ctx, "m42") })
    ch := g.DoChan("m42", load) // the same, as a channel you can select on
    g.Forget("m42")             // later calls start a new load instead of joining this one
    ```

    `golang.org/x/sync/singleflight` allows one call in flight per key.
    Duplicates wait and receive the same result. `shared` reports that others
    did too. `DoChan` returns a `<-chan singleflight.Result` (`Val`, `Err`,
    `Shared`) that's buffered and never closed, so each caller can `select` on
    it alongside its own `ctx.Done()`. Results come back as `any`, and they're
    shared: every caller gets the same value, including any pointers or slices
    in it, so treat it as read-only. And it's per process: ten pods means up to
    ten loads (Day 32).

---

### Stampedes, and why the load is detached

A popular key expires, a hundred requests miss at once, and a hundred
identical queries hit the database at its worst moment. `singleflight`
collapses concurrent misses for a key into one load.

The subtle part is whose context that load runs under. Say it used the first
caller's `ctx`, and that caller gave up (a client disconnect, a short
deadline). Then the load is cancelled, and every other waiter fails because
of someone else's impatience. `Loader` runs the load under
`context.WithoutCancel(ctx)`: values such as trace IDs survive, cancellation
doesn't. Each caller then waits with its own `ctx` in a `select` on the
`DoChan` channel. `TestLoaderCallerCancellation` pins this down. Since
nothing cancels the detached load, the load function should bound itself,
for example with a timeout around the database call.

Errors aren't cached, so the next miss retries. **Negative caching**
(remembering "not found" briefly) protects the source from repeated lookups
of keys that don't exist, such as a flood of invalid API keys. The cost is a
delay before a newly created key works. `payd` doesn't do it, and Day 22's
rate limiter covers the flood. TTL jitter, so that keys loaded together
don't expire together, is Day 32.

!!! info "Internals"
    A panic inside a `DoChan` load can't be recovered. singleflight
    re-panics it on a fresh goroutine so the waiting channels can't block
    forever, and that crashes the process. With `Do`, the panic reaches
    every waiting caller instead.

!!! tip "Production note"
    `Invalidate` races with a load already in flight. A load that read the
    old merchant before a key rotation can still `Set` it after the
    `Delete`. Then the old key works until the TTL runs out. A generation
    counter checked before `Set` closes the window. `payd` accepts it
    because the TTL bounds it. Say so when you're asked.

### Lock granularity and sharding

`BenchmarkGetParallel` reads 1,024 keys from all goroutines, through one LRU
behind one mutex and through 32 shards. On the author's machine (Apple M4
Pro):

| `-cpu` | single-lock | sharded-32 |
|---|---|---|
| 1 | 28.6 ns/op | 41.9 ns/op |
| 4 | 178 ns/op | 59.9 ns/op |
| 8 | 261 ns/op | 73.7 ns/op |

`RunParallel` reports wall-clock time divided by total operations, so
perfect scaling would make ns/op fall as CPUs are added. The single lock
gets about 9x slower per operation from 1 to 8 CPUs: every `Get` takes the
same mutex and writes the same list. Sharding costs about 13 ns at one CPU
(an extra hash and an indirection) and is about 3.5x faster at 8.

What sharding gives up: capacity and LRU order are per shard. A hot shard
evicts while a cold one has room. And the victim is the least recent entry
in its shard, not in the whole cache. For a cache, approximate LRU is
usually fine. The shard count is a power of two, so the index is a mask. The
hash is `hash/maphash` with a random per-process seed, so nobody can craft
keys that all land in one shard.

### False sharing

<div class="illo" data-illo="false-sharing"></div>

Two counters on one cache line, written from different cores, make the line
bounce between them though nothing is logically shared. Pad them apart.

??? info "What's happening"
    Two variables in one cache line, written by different cores, make the line
    bounce between them even though nothing is logically shared. Go never
    reorders struct fields, and padding follows C rules, so adjacent counters
    share a line unless you separate them.

    ```go
    type shardStats struct {
        hits   atomic.Int64
        misses atomic.Int64
        _      [128 - 16]byte // one line per shard: 128 covers arm64 and amd64
    }

    var stats [32]shardStats // each shard's goroutines write only their own line
    ```

    Go's runtime pads to 128 bytes on arm64 (Apple silicon uses 128-byte lines
    for this purpose) and to 64 on amd64. `golang.org/x/sys/cpu.CacheLinePad`
    has the per-architecture size if you'd rather not hard-code it. Measure
    before and after: padding costs memory, and it only helps when the counters
    really are written from different cores. Field order matters for size too:
    `{bool; int64; bool}` is 24 bytes and `{int64; bool; bool}` is 16, which
    `unsafe.Sizeof` shows.

---

## S2 · Build {#s2-build}

20 minutes.

You synced the tests for this stretch on [Day 19](day-19.md#s2-build). If Day 19 isn't green yet, finish it first.

### Singleflight and shards {#s4-singleflight-and-shards}

Write `internal/cache/loader.go`: `Cache`, `Loader` with a
`singleflight.Group`, and `Sharded`. Then measure:

```sh
go test -race ./internal/cache
go test -run '^$' -bench Parallel -cpu 1,4,8 ./internal/cache
```

Compare your numbers with the table in S2. The absolute numbers will
differ. Look at how each column changes as `-cpu` grows.

---

## S3 · Finish and explain {#s3-finish-and-explain}

20 minutes.

Finish today's build step until its tests pass. Then answer the question out loud, as you would to a colleague or an interviewer. Take three or four minutes, then open the model answer to compare.

> What is a cache stampede, and how does singleflight prevent it?

??? note "Model answer"
    1. **A stampede:** a hot key expires and many requests miss at once, all hitting the database for the same value.
    2. **singleflight** lets the first caller run the load while the others wait for its result, so the backend sees one request per key.
    3. **Detach the load from the first caller's context,** or one caller's cancellation fails everyone waiting on it.
    4. **Also useful:** TTL jitter so keys don't expire together, and serving a stale value while one request refreshes it.

## Wrap-up

Next: [Day 21 · Locks in practice](day-21.md), which carries on from here.
