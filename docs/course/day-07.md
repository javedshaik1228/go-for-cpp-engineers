# Day 7 · sync, atomics and caches

From Day 8 on, every API request starts by authenticating a merchant, and
you don't want each one to reach the database. Today you build the cache
layer: a generic LRU with a per-entry TTL, a sharded variant for read-heavy
concurrency, and a loader that turns a stampede of misses into one load. The
merchant directory, with API-key authentication, sits on top. Along the way
you meet Go's mutexes, atomics without `memory_order`, and the memory model
underneath both.

| | Session | What you do |
|---|---|---|
| S1 | [Concepts](#s1-concepts) | `Mutex` and `RWMutex` specifics, `OnceValue`, atomics without `memory_order`, the memory model, singleflight |
| S2 | [Internals and gotchas](#s2-internals-and-gotchas) | False sharing, callbacks under locks, a race the detector caught, sharding, stampedes, secrets |
| S3 | [Build: an LRU with TTL](#s3-an-lru-with-ttl) | `cache.LRU[K, V]`: `container/list`, lazy expiry, `onEvict` outside the lock |
| S4 | [Build: singleflight and shards](#s4-singleflight-and-shards) | `Loader[V]` and `Sharded[V]`, then a benchmark |
| S5 | [Build: the merchant directory](#s5-the-merchant-directory) | `merchant.Directory`: cached lookups and API-key authentication |
| S6 | [Drill](#s6-drill) | A thread-safe LRU/TTL cache and stampedes, out loud |

**By the end of today** `go test -race ./...` is green, 100 concurrent misses
cost one load, you've measured one lock against 32 shards on your own
machine, and you can design a cache for a hot read path out loud, stampede
protection included.

| C++ you know | Go you'll use today |
|---|---|
| `std::mutex` | `sync.Mutex`: ready as declared, not reentrant, no owner |
| `std::shared_mutex` | `sync.RWMutex` |
| `std::call_once`, function-local statics | `sync.Once`, `sync.OnceValue` |
| `std::atomic<T>` with a `memory_order` | `atomic.Int64`, `atomic.Pointer[T]`: always sequentially consistent |
| `std::list` plus `std::unordered_map` | `container/list` plus `map[K]*list.Element` |
| `alignas(std::hardware_destructive_interference_size)` | Manual padding, or `cpu.CacheLinePad` from `golang.org/x/sys/cpu` |
| OpenSSL's `CRYPTO_memcmp` | `crypto/subtle.ConstantTimeCompare` |

---

## S1 · Concepts {#s1-concepts}

20 minutes. Read, and run the snippets that look surprising.

### sync.Mutex does less than std::mutex

```go
type Counts struct {
    mu sync.Mutex // the zero value is an unlocked mutex: no constructor
    m  map[string]int
}

func (c *Counts) Inc(k string) { // pointer receiver: never copy a mutex
    c.mu.Lock()
    defer c.mu.Unlock() // Go's lock_guard: runs on every return and on panic
    c.m[k]++
}
```

- **Not reentrant.** Locking twice from the same goroutine deadlocks.
  There's no `std::recursive_mutex`, and no goroutine identity to build one
  on. Split the code into a public method that locks and a helper that
  documents "`c.mu` must be held".
- **No owner.** Any goroutine may unlock a mutex that another goroutine
  locked. It's legal, and almost always a design smell.
- **Not copyable after first use.** A copy carries the lock state with it.
  A struct with a mutex travels by pointer, and `go vet`'s `copylocks` check
  reports copies, including value receivers.
- **Not strictly FIFO.** In normal mode a woken waiter competes with
  goroutines that have just arrived, and those usually win because they're
  already on a CPU. If a waiter has waited more than 1 ms, the mutex switches
  to **starvation mode** and hands ownership directly to the waiter at the
  front of the queue, in FIFO order. You get throughput in the common case
  and bounded waits under contention.
- **`TryLock` exists** (Go 1.18), and its own docs say correct uses are
  rare. Reaching for it usually means the locking design needs another look.

=== "C++"

    ```cpp
    class Cache {
        std::mutex mu_;
        std::unordered_map<Key, Node*> index_;
        void remove_locked(Node* n);  // caller holds mu_
      public:
        bool erase(const Key& k) {
            std::scoped_lock lk(mu_);
            auto it = index_.find(k);
            if (it == index_.end()) return false;
            remove_locked(it->second);
            return true;
        }
    };
    ```

=== "Go"

    ```go
    // removeElement removes el. c.mu must be held.
    func (c *LRU[K, V]) removeElement(el *list.Element) { /* ... */ }

    func (c *LRU[K, V]) Delete(k K) bool {
        c.mu.Lock()
        defer c.mu.Unlock()
        el, ok := c.items[k]
        if ok {
            c.removeElement(el)
        }
        return ok
    }
    ```

### RWMutex

`RLock` is shared and `Lock` is exclusive, as with `std::shared_mutex`.
Once a writer is waiting, new readers block, so writers can't starve. The
flip side is that taking `RLock` twice in one goroutine can deadlock if a
writer arrives in between.

An `RWMutex` pays off only when reads dominate **and** the critical section
is long enough to amortize the extra bookkeeping. Every `RLock` is still an
atomic add on a shared counter, so heavy read traffic still moves one cache
line between cores. For a map lookup, a plain `Mutex` is often as fast.
Today's `MemSource` lookups are true reads and use an `RWMutex`. The LRU's
`Get` moves the entry to the front of the list, a read that writes, so it
needs a `Mutex`.

### Once, OnceFunc and OnceValue

```go
var config = sync.OnceValue(func() Config { return parseConfig(os.Getenv("PAYD_CONFIG")) })

cfg := config() // the first call runs the function; every call returns its result
```

- `once.Do(f)` runs `f` exactly once. If `f` panics, `Do` counts it as done,
  and later calls do nothing.
- `OnceFunc`, `OnceValue` and `OnceValues` (Go 1.21) wrap a function. If it
  panics, every call re-raises the same panic. `OnceValues` returns a
  `(T, error)` pair, which suits "load once" code.
- Go has no function-local statics. Package-level variables initialize
  before `main`, so lazy initialization is `sync.OnceValue`.

`sync.Cond` exists and mirrors `std::condition_variable`, but you can't
`select` on it or combine it with a context. A channel usually reads better:
close it to broadcast, buffer it to signal.

!!! example "Try it: OnceValue, atomics and a mutex"
    A thousand goroutines share one lazily loaded config, an atomic
    counter and a mutex-guarded map. Press **Run**, or **Edit** to change
    it first.

    ```go title="examples/tryit/day07-sync/main.go"
    --8<-- "examples/tryit/day07-sync/main.go"
    ```

### sync/atomic has one memory order

The typed atomics (Go 1.19) are `atomic.Int32`, `Int64`, `Uint32`,
`Uint64`, `Uintptr`, `Bool`, `Pointer[T]` and `Value`, with `Load`,
`Store`, `Add`, `Swap`, `CompareAndSwap`, and `And`/`Or` since Go 1.23.

=== "C++"

    ```cpp
    std::atomic<std::int64_t> hits{0};
    hits.fetch_add(1, std::memory_order_relaxed);   // you pick the ordering
    auto n = hits.load(std::memory_order_acquire);

    std::atomic<std::shared_ptr<const Config>> current;  // C++20
    ```

=== "Go"

    ```go
    var hits atomic.Int64
    hits.Add(1)      // sequentially consistent
    n := hits.Load() // also sequentially consistent: there's no other choice

    var current atomic.Pointer[Config] // copy-on-write config: readers never lock
    current.Store(&next)
    cfg := current.Load()
    ```

Every atomic operation in Go is sequentially consistent. There's no
`memory_order_relaxed`, no acquire/release, no fences. You give up a little
speed on weakly ordered CPUs and never have to argue about orderings in
review. Prefer the typed values to the old `atomic.AddInt64(&x, 1)`
functions: every access is atomic by construction, `Int64` is 64-bit aligned
even on 32-bit platforms, and `vet` reports copies.

### The Go memory model

- **DRF-SC.** A program without data races behaves as if it ran
  sequentially consistently. That's the same promise C++ makes to race-free
  programs.
- **Synchronizes-before edges** come from channels (a send before the
  matching receive completes; a close before a receive that sees it), locks
  (the nth `Unlock` before the next `Lock`), `Once`, `WaitGroup`, atomics,
  and the `go` statement (before the goroutine starts). A goroutine's exit
  synchronizes with nothing.
- **A racy program is not undefined behavior in the C++ sense.** A racy
  read of a word-sized location sees some value that was actually written
  there. But values bigger than a word can **tear**. A reader can get a
  slice header's pointer from one write and its length from another, or an
  interface's type from one and its data from another. The bounds check
  uses the torn length, so the result is memory corruption or a crash.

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

### Picking the tool

| You need to | Reach for |
|---|---|
| Keep a few fields consistent with each other | `sync.Mutex` |
| Guard read-mostly data with long reads | `sync.RWMutex` |
| Count, or flip a flag | `atomic.Int64`, `atomic.Bool` |
| Swap a whole immutable snapshot | `atomic.Pointer[T]` |
| Initialize something once, lazily | `sync.OnceValue` |
| Hand data, or ownership of it, to another goroutine | A channel |
| Collapse duplicate concurrent loads | `singleflight` |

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
    Duplicates wait and receive the same result; `shared` reports that others
    did too. `DoChan` returns a `<-chan singleflight.Result` (`Val`, `Err`,
    `Shared`) that's buffered and never closed, so each caller can `select` on
    it alongside its own `ctx.Done()`. Results come back as `any`, and they're
    shared: every caller gets the same value, including any pointers or slices
    in it, so treat it as read-only. And it's per process: ten pods means up to
    ten loads (Day 11).

---

## S2 · Internals and gotchas {#s2-internals-and-gotchas}

20 minutes.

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

### Never call user code under your lock

`onEvict` is user code. If `Set` called it while holding `c.mu` and the
callback touched the cache (`Len`, `Set`, a metric that reads it), it would
deadlock on the non-reentrant mutex. Even when it doesn't, a slow callback
(logging, a network call) stalls every other caller. So `Set` removes the
victim under the lock, unlocks, and only then calls `onEvict`.
`TestLRUEvictCallbackCanUseTheCache` calls `Len` from the callback: if `Set`
still holds the lock, the callback deadlocks and the test fails after two
seconds (it runs the evicting `Set` on another goroutine so it can time out). `Delete`
doesn't call `onEvict`: the caller already knows what it removed.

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
C++; the habit worth keeping is running the concurrent test under `-race`
from the first commit.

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
evicts while a cold one has room, and the victim is the least recent entry
in its shard, not in the whole cache. For a cache, approximate LRU is
usually fine. The shard count is a power of two so the index is a mask, and
the hash is `hash/maphash` with a random per-process seed, so nobody can
craft keys that all land in one shard.

### Stampedes, and why the load is detached

A popular key expires, a hundred requests miss at once, and a hundred
identical queries hit the database at its worst moment. `singleflight`
collapses concurrent misses for a key into one load.

The subtle part is whose context that load runs under. If it used the first
caller's `ctx` and that caller gave up (a client disconnect, a short
deadline), the load would be cancelled and every other waiter would fail for
someone else's impatience. `Loader` runs the load under
`context.WithoutCancel(ctx)`: values such as trace IDs survive, cancellation
doesn't. Each caller then waits with its own `ctx` in a `select` on the
`DoChan` channel. `TestLoaderCallerCancellation` pins this down. Since
nothing cancels the detached load, the load function should bound itself,
for example with a timeout around the database call.

Errors aren't cached, so the next miss retries. **Negative caching**
(remembering "not found" briefly) protects the source from repeated lookups
of keys that don't exist, such as a flood of invalid API keys, at the cost
of a delay before a newly created key works. `payd` doesn't do it, and
Day 8's rate limiter covers the flood. TTL jitter, so that keys loaded
together don't expire together, is Day 11.

!!! info "Internals"
    A panic inside a `DoChan` load can't be recovered. singleflight
    re-panics it on a fresh goroutine so the waiting channels can't block
    forever, and that crashes the process. With `Do`, the panic reaches
    every waiting caller instead.

!!! tip "Production note"
    `Invalidate` races with a load already in flight: a load that read the
    old merchant before a key rotation can still `Set` it after the
    `Delete`, and the old key then works until the TTL runs out. A
    generation counter checked before `Set` closes the window. `payd`
    accepts it because the TTL bounds it; say so when you're asked.

### Time in a TTL cache

`time.Now()` carries a monotonic clock reading, and `Before`, `After` and
`Sub` use it, so a wall-clock step from NTP doesn't expire entries early or
keep them alive too long. Compare instants with `Before`, `After` and `Equal`, never `==`, which
also compares the monotonic reading and the location. Expiry is lazy: an
entry goes when a `Get` finds it expired, and `Len` counts expired entries
nobody has touched. A background sweeper would bound memory for keys that
are never read again; a capacity-bounded LRU already does.

### Comparing secrets

`Authenticate` hashes the presented API key with SHA-256, looks the merchant
up by hash, and then compares hashes with `subtle.ConstantTimeCompare`,
whose running time doesn't depend on where the first differing byte is.
`==` and `bytes.Equal` can return early, which leaks how many leading bytes
matched to anyone who can time enough requests. The lookup already went by
hash, so here the compare is belt and braces, but the rule stays simple: no
code path compares secrets with `==`. A plain SHA-256 suits API keys because
they're long and random. Passwords need a slow KDF such as Argon2, because
guessing them is cheap.

### defer Unlock, or not

Since Go 1.14 most defers are open-coded, close to the cost of a direct
call, so `defer mu.Unlock()` is the default: it runs on every return path
and on panic. `LRU.Get` and `Set` unlock explicitly because code has to run
after the unlock (`onEvict`) and the paths diverge. When you do that, keep
the function short enough that every path is visible at a glance.

---

## S3–S5 · Build {#s3-s5-build}

About 60 minutes: one session per step below.

### Start

```sh
cd ~/code/payd
"$COURSE/scripts/sync-tests.sh" 07 .
go test ./...   # internal/cache and internal/merchant don't build yet
```

`singleflight` lives in `golang.org/x/sync`, already in `go.mod` since
Day 6. If Day 6 isn't finished, `"$COURSE/scripts/checkpoint.sh" 06 .`
replaces your code with the Day 6 solution. Commit first: it overwrites
files.

### The API to implement

Two new packages, `internal/cache` and `internal/merchant`:

```go
// internal/cache
type LRU[K comparable, V any] struct{ /* unexported fields */ }

func NewLRU[K comparable, V any](capacity int, ttl time.Duration, onEvict func(K, V)) *LRU[K, V] // panics if capacity < 1
func (c *LRU[K, V]) Get(k K) (V, bool)
func (c *LRU[K, V]) Set(k K, v V)
func (c *LRU[K, V]) Delete(k K) bool
func (c *LRU[K, V]) Len() int

type Cache[V any] interface { // what a Loader fills: *LRU[string, V] or *Sharded[V]
    Get(key string) (V, bool)
    Set(key string, v V)
    Delete(key string) bool
}

type Loader[V any] struct{ /* unexported fields */ }

func NewLoader[V any](c Cache[V], load func(ctx context.Context, key string) (V, error)) *Loader[V]
func (l *Loader[V]) Get(ctx context.Context, key string) (V, error)
func (l *Loader[V]) Forget(key string)

type Sharded[V any] struct{ /* unexported fields */ }

func NewSharded[V any](shards, perShard int, ttl time.Duration) *Sharded[V] // shards rounds up to a power of two
func (s *Sharded[V]) Get(key string) (V, bool)
func (s *Sharded[V]) Set(key string, v V)
func (s *Sharded[V]) Delete(key string) bool
func (s *Sharded[V]) Len() int

// internal/merchant
type ID string

type Merchant struct {
    ID            ID
    Name          string
    APIKeyHash    [32]byte // SHA-256 of the API key; the key itself is never stored
    WebhookURL    string
    WebhookSecret []byte
    FeeBPS        int64 // basis points: 300 is 3%
}

var ErrNotFound, ErrUnauthorized error

func HashKey(apiKey string) [32]byte

type Source interface {
    ByID(ctx context.Context, id ID) (Merchant, error)
    ByKeyHash(ctx context.Context, hash [32]byte) (Merchant, error)
}

type MemSource struct{ /* unexported fields */ }

func NewMemSource(ms ...Merchant) *MemSource
func (s *MemSource) Put(m Merchant) // adds or replaces; drops the old key hash
func (s *MemSource) ByID(ctx context.Context, id ID) (Merchant, error)
func (s *MemSource) ByKeyHash(ctx context.Context, hash [32]byte) (Merchant, error)

type Directory struct{ /* unexported fields */ }

func NewDirectory(src Source, size int, ttl time.Duration) *Directory
func (d *Directory) Get(ctx context.Context, id ID) (Merchant, error)
func (d *Directory) Authenticate(ctx context.Context, apiKey string) (Merchant, error)
func (d *Directory) Invalidate(m Merchant) // after a key rotation
```

Rules the tests check:

- **Eviction order.** At capacity, `Set` evicts the least recently used
  entry. `Get` counts as a use. `Set` on an existing key updates it in place
  and moves it to the front, without evicting anything.
- **`onEvict`** runs for capacity and expiry evictions, in order, and not
  for `Delete`. It may call back into the cache.
- **TTL** (with synctest). An entry expires when its age reaches the TTL:
  exactly 60s old with a one-minute TTL is expired. `Set` resets the TTL, and
  `ttl <= 0` never expires. `Delete` reports whether the key was there, and
  `Len` includes expired entries not yet removed.
- **Concurrency.** Sixteen goroutines mixing `Set`, `Get` and `Delete` keep
  `-race` quiet and `Len` within capacity.
- **`Loader`.** 100 concurrent misses for one key cause exactly one load. A
  hit doesn't load. After the TTL, exactly one reload; after `Forget`, a
  reload. Errors are returned and not cached. An impatient caller gets
  `DeadlineExceeded` while a patient one gets the value, and the shared load
  never sees a cancellation.
- **`Sharded`.** 5 shards become 8, `Len` stays within shards × perShard,
  and both `*LRU[string, V]` and `*Sharded[V]` satisfy `Cache[V]`.
- **No leaks.** The cache package runs goleak in `TestMain`.
- **`merchant`.** `HashKey` is deterministic. Six `Authenticate` calls with
  one key query the source once. An empty key, a wrong key and the right key
  plus one character all fail with `ErrUnauthorized`. `Get` is cached and
  refetches once after the TTL; an unknown ID fails with `ErrNotFound`.
  After a key rotation and `Invalidate`, the old key fails and the new one
  works.

### S3 · An LRU with TTL {#s3-an-lru-with-ttl}

Write `internal/cache/lru.go`: the package comment, `LRU`, `NewLRU` and the
four methods. A `container/list` keeps recency order (front is most
recent), and a map points from key to list element. The test file also uses
`Cache`, `Loader` and `Sharded`, so stub them to compile.

```sh
go test -race -run LRU ./internal/cache
```

### S4 · Singleflight and shards {#s4-singleflight-and-shards}

Write `internal/cache/loader.go`: `Cache`, `Loader` with a
`singleflight.Group`, and `Sharded`. Then measure:

```sh
go test -race ./internal/cache
go test -run '^$' -bench Parallel -cpu 1,4,8 ./internal/cache
```

Compare your numbers with the table in S2. The absolute numbers will
differ; look at how each column changes as `-cpu` grows.

### S5 · The merchant directory {#s5-the-merchant-directory}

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
        --8<-- "solutions/day07/internal/cache/cache_test.go"
        ```

    === "merchant_test.go"

        ```go
        --8<-- "solutions/day07/internal/merchant/merchant_test.go"
        ```

??? tip "Hint 1: the list and the map"
    List elements hold a `*entry[K, V]` with the key, the value and the
    expiry; the key is there so eviction from the back can delete the map
    entry too. The map is `map[K]*list.Element`. `Get` calls
    `c.ll.MoveToFront(el)`; a new `Set` calls `c.ll.PushFront`, then removes
    `c.ll.Back()` if `Len` exceeds the capacity. Read the entry back with
    `el.Value.(*entry[K, V])`.

??? tip "Hint 2: evicting outside the lock"
    In `Set`, keep the victim's `*entry` in a local, remove it from the list
    and the map under the lock, `Unlock`, then call
    `onEvict(victim.key, victim.val)`. Expiry in `Get` works the same way. And copy `e.val` into
    a local **before** unlocking in `Get` (S2 has the story).

??? tip "Hint 3: the loader"
    Return on a cache hit. On a miss, compute
    `loadCtx := context.WithoutCancel(ctx)` and call
    `l.group.DoChan(key, ...)` with a function that loads with `loadCtx` and
    calls `l.cache.Set` on success. Then `select` on the returned channel and
    `ctx.Done()`, and convert with `r.Val.(V)`. `Forget` deletes from the
    cache and calls `l.group.Forget`.

??? tip "Hint 4: shards and API keys"
    Round up with `for n < shards { n <<= 1 }`, keep `mask = n - 1`, pick a
    shard with `maphash.String(s.seed, key) & s.mask`, and make the seed once
    with `maphash.MakeSeed()`. In `Directory`, the key-hash loader's cache key
    is `hex.EncodeToString(h[:])`, and its load function decodes it back into
    a `[32]byte` with `hex.Decode`.

??? success "Reference solution"

    === "lru.go"

        ```go
        --8<-- "solutions/day07/internal/cache/lru.go"
        ```

    === "loader.go"

        ```go
        --8<-- "solutions/day07/internal/cache/loader.go"
        ```

    === "merchant.go"

        ```go
        --8<-- "solutions/day07/internal/merchant/merchant.go"
        ```

Commit when it's green:

```sh
git add -A && git commit -m "Day 7: LRU cache, singleflight loader, merchant directory"
```

---

## S6 · Drill {#s6-drill}

20 minutes. Set the timer, answer out loud as if to an interviewer (aim
for 3–4 minutes), then open the model answer and compare.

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
    5. **Memory bound.** Entries are easy to count; variable-size values
       need a cost per entry and a byte budget.
    6. **Stampede protection.** singleflight per key; the shared load
       detached from any one caller's cancellation (`WithoutCancel`) with its
       own timeout, each caller waiting with its own `ctx`;
       stale-while-revalidate (serve the expired value, refresh in the
       background); TTL jitter so keys loaded together don't expire together.
       singleflight is per process, so coalescing across instances needs a
       distributed lock or a guard in Redis (Day 11).
    7. **Testing.** A `-race` hammer test, synctest for TTLs, a stampede test
       that counts loads, and a callback test that would deadlock.

    **Follow-ups to expect.**

    - *"Why not `sync.Map`?"* It's tuned for keys written once and read many
      times, or for goroutines working on disjoint key sets. It has no
      eviction, no TTL and no bound.
    - *"How would you know the lock is the bottleneck?"* A `RunParallel`
      benchmark at increasing `-cpu`, and the mutex profile in production
      (Day 14).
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
token-bucket rate limiter is Day 8). See the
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
`std::mutex` → `sync.Mutex` (not reentrant, no owner); `std::shared_mutex`
→ `sync.RWMutex`; `std::call_once` → `sync.Once` and `sync.OnceValue`;
`std::atomic<T>` with `memory_order` → `sync/atomic`, sequentially
consistent only; a `std::list` plus `std::unordered_map` LRU →
`container/list` plus a map.
