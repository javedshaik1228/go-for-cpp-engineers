# Day 19 · Mutexes and atomics

From Day 22 on, every API request starts by authenticating a merchant, and
you don't want each one to reach the database. Today you build the cache
layer. It has three parts:

- a generic LRU with a per-entry TTL
- a sharded variant for read-heavy concurrency
- a loader that turns a stampede of misses into one load.

The merchant directory, with API-key authentication, sits on top. Along the
way you meet Go's mutexes, atomics without `memory_order`, and the memory
model underneath both.

| | Session | What you do |
|---|---|---|
| S1 | [Learn](#s1-learn) | sync.Mutex does less than std::mutex. RWMutex. Once, OnceFunc and OnceValue. sync/atomic has one memory order. … |
| S2 | [Build](#s2-build) | An LRU with TTL |
| S3 | [Finish and explain](#s3-finish-and-explain) | Get today's tests green, then answer one question out loud |

**By the end of today** you have a thread-safe LRU cache with expiry, and you can choose between a mutex, an RWMutex and an atomic.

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

## S1 · Learn {#s1-learn}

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
  already on a CPU. If a waiter has waited more than 1 ms, the mutex
  switches to **starvation mode**. Then it gives ownership directly to the
  waiter at the front of the queue, in FIFO order. You get throughput in the
  common case and bounded waits under contention.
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

### Time in a TTL cache

`time.Now()` carries a monotonic clock reading, and `Before`, `After` and
`Sub` use it, so a wall-clock step from NTP doesn't expire entries early or
keep them alive too long. Compare instants with `Before`, `After` and `Equal`, never `==`, which
also compares the monotonic reading and the location. Expiry is lazy: an
entry goes when a `Get` finds it expired, and `Len` counts expired entries
nobody has touched. A background sweeper would bound memory for keys that
are never read again. A capacity-bounded LRU already does.

### defer Unlock, or not

Since Go 1.14 most defers are open-coded, close to the cost of a direct
call. So `defer mu.Unlock()` is the default: it runs on every return path
and on panic. `LRU.Get` and `Set` unlock explicitly because code has to run
after the unlock (`onEvict`) and the paths diverge. When you do that, keep
the function short enough that every path is visible at a glance.

---

---

## S2 · Build {#s2-build}

20 minutes.

### Start

```sh
cd ~/code/payd
course sync 19 .
go test ./...   # internal/cache and internal/merchant don't build yet
```

`singleflight` lives in `golang.org/x/sync`, already in `go.mod` since
Day 18. If Day 18 isn't finished, `course checkpoint 18 .`
replaces your code with the Day 18 solution. Commit first: it overwrites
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
  hit doesn't load. After the TTL, exactly one reload. After `Forget`, a
  reload. Errors are returned and not cached. An impatient caller gets
  `DeadlineExceeded` while a patient one gets the value, and the shared load
  never sees a cancellation.
- **`Sharded`.** 5 shards become 8, `Len` stays within shards × perShard,
  and both `*LRU[string, V]` and `*Sharded[V]` satisfy `Cache[V]`.
- **No leaks.** The cache package runs goleak in `TestMain`.
- **`merchant`.** `HashKey` is deterministic. Six `Authenticate` calls with
  one key query the source once. An empty key, a wrong key and the right key
  plus one character all fail with `ErrUnauthorized`. `Get` is cached and
  refetches once after the TTL. An unknown ID fails with `ErrNotFound`.
  After a key rotation and `Invalidate`, the old key fails and the new one
  works.

### An LRU with TTL {#s3-an-lru-with-ttl}

Write `internal/cache/lru.go`: the package comment, `LRU`, `NewLRU` and the
four methods. A `container/list` keeps recency order (front is most
recent), and a map points from key to list element. The test file also uses
`Cache`, `Loader` and `Sharded`, so stub them to compile.

```sh
go test -race -run LRU ./internal/cache
```

---

## S3 · Finish and explain {#s3-finish-and-explain}

20 minutes.

Finish today's build step until its tests pass. Then answer the question out loud, as you would to a colleague or an interviewer. Take three or four minutes, then open the model answer to compare.

> When would you use a `sync.Mutex`, a `sync.RWMutex`, and `sync/atomic`?

??? note "Model answer"
    1. **Mutex** by default: simplest, and fast when uncontended. Keep the critical section short and never call unknown code under it.
    2. **RWMutex** only when reads vastly outnumber writes and the read sections are long enough to outweigh its extra cost. Measure before switching.
    3. **Atomics** for a single word: counters, flags, a pointer swapped as a whole. Go's atomics are sequentially consistent. There is no `memory_order` to choose.
    4. **Channels** when ownership of data moves between goroutines rather than being shared.

## Wrap-up

Next: [Day 20 · singleflight and sharding](day-20.md), which carries on from here.
