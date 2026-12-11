# Day 61 · Live coding: concurrency problems under `-race`

The Go live-coding round is nearly always concurrency: a worker pool, a
cache, a pipeline, a crawler, in 30 to 45 minutes with someone watching.
Today you solve the four that come up most, each against a test file, the
way you'd want to in the room: think aloud, test early, prove it with
`-race`.

| | Session | What you do |
|---|---|---|
| S1 | [Learn](#s1-learn) | How the round is scored; Five patterns that solve most problems; Leaks, the silent fail |
| S2 | [Build](#s2-build) | Two problems against the clock |
| S3 | [Finish and explain](#s3-finish-and-explain) | A third problem, then explain one solution out loud |

**By the end of today** you've written a bounded parallel map, a TTL
cache, a pub/sub broker or a crawler from an empty file under time
pressure, each passing its tests with the race detector on and no
goroutine left behind.

| C++ you'd reach for | Go you'll write today |
|---|---|
| `std::counting_semaphore` | A buffered channel of `struct{}` |
| `std::latch` / joining a `std::vector<std::thread>` | `sync.WaitGroup` with `wg.Go` |
| `std::stop_token` | `context.Context`, checked in every `select` |
| `std::call_once` | `sync.Once`, for "first error wins" and idempotent `Close` |

---

## S1 · Learn {#s1-learn}

20 minutes. Read, and run the snippets that look surprising.

### How the round is scored

The take-home playbook's [live-coding section](../interview/take-home.md#pair-programming)
covers the behaviour: think aloud, restate the problem, test early,
smallest working version first. For concurrency problems, interviewers
also check four specific things:

1. **Correct under concurrency:** no data races, no lost results. Run
   `go test -race` and say so.
2. **Bounded:** a limit on goroutines or memory, not one goroutine per
   item of an unbounded input.
3. **Cancellable:** honours a `context.Context`; stops promptly on error.
4. **Clean exit:** every goroutine you start ends. A function that
   returns while its goroutines still run, or block forever, is a leak,
   and the most common reason a working-looking answer scores low.

### Five patterns that solve most problems

| Pattern | Shape | Problems it solves |
|---|---|---|
| **Semaphore** | `sem := make(chan struct{}, n)`; send before work, receive after | Bounded parallelism with per-item goroutines |
| **Worker pool** | N goroutines `for j := range jobs`; close `jobs` to stop them | Fixed concurrency over a stream |
| **First error wins** | `sync.Once` storing the error and calling `cancel()` | Fail fast across goroutines (what `errgroup` does) |
| **Owner goroutine** | One goroutine owns the state; others talk to it by channel | Caches, schedulers, Raft (Day 50) |
| **Lock around a map, never around I/O** | `mu.Lock(); read/modify; mu.Unlock()`, then do the slow thing | Every shared-state problem |

Say which one you're using and why before you type: "Results must keep
input order, so each goroutine writes its own index of a preallocated
slice, and nothing needs a lock."

### Leaks, the silent fail

A goroutine blocked forever on a channel nobody reads is never collected.
The usual causes, all worth naming in the room:

- **Unbuffered send after the receiver gave up** (a timeout, a cancelled
  context). Fix: a buffer of one, or `select` with `ctx.Done()` on the send
  too.
- **`range` over a channel that's never closed.** Decide who closes each
  channel: the sender, once, when there's nothing left to send.
- **A background goroutine with no stop signal.** Give it a `stop`
  channel or context, and a `Close` that waits for it to exit.

`testing/synctest` makes leaks visible: `synctest.Test` fails if any
goroutine started in the bubble is still running when the test function
returns. All of today's tests use it.

---

## S2 · Build {#s2-build}

20 minutes.

### Set up

Each problem is a test file in the course repo under
`examples/interview/`. Make an empty module, copy one test file in, and
write the code until it passes:

```sh
mkdir -p ~/code/live && cd ~/code/live
go mod init example.com/examples   # the tests import example.com/examples/interview/...
mkdir -p interview/parallelmap
cp <course repo>/examples/interview/parallelmap/parallelmap_test.go interview/parallelmap/
go test -race ./interview/parallelmap
```

Pick **two** of the four. Give each 10 minutes, a timer running, and say
what you're doing out loud as you go. If you finish early, take a third.

### 1 · Bounded parallel map {#s2-parallel-map}

```go
// Map calls fn on every item, at most limit at once (limit < 1 means 1),
// and returns the results in input order. The first error cancels the
// context the other calls get, stops new calls starting, and is returned.
// Map waits for running calls, so no goroutine outlives it.
func Map[T, R any](ctx context.Context, items []T, limit int,
    fn func(context.Context, T) (R, error)) ([]R, error)
```

??? note "Tests: `parallelmap_test.go`"
    ```go
    --8<-- "examples/interview/parallelmap/parallelmap_test.go"
    ```

??? success "A solution"
    ```go
    --8<-- "examples/interview/parallelmap/parallelmap.go"
    ```

### 2 · TTL cache with a janitor {#s2-ttl-cache}

```go
func New[K comparable, V any](ttl, sweep time.Duration) *Cache[K, V]
func (c *Cache[K, V]) Set(k K, v V)
func (c *Cache[K, V]) Get(k K) (V, bool) // expired entries invisible at once
func (c *Cache[K, V]) Delete(k K)
func (c *Cache[K, V]) Len() int
func (c *Cache[K, V]) Close()            // stops the janitor; idempotent
```

??? note "Tests: `ttlcache_test.go`"
    ```go
    --8<-- "examples/interview/ttlcache/ttlcache_test.go"
    ```

??? success "A solution"
    ```go
    --8<-- "examples/interview/ttlcache/ttlcache.go"
    ```

### 3 · Pub/sub without a slow subscriber blocking {#s2-pubsub}

```go
func New[T any](buffer int) *Broker[T]
func (b *Broker[T]) Subscribe() (<-chan T, func()) // the func unsubscribes and closes
func (b *Broker[T]) Publish(v T) int              // never blocks; returns deliveries
func (b *Broker[T]) Close()
```

??? note "Tests: `pubsub_test.go`"
    ```go
    --8<-- "examples/interview/pubsub/pubsub_test.go"
    ```

??? success "A solution"
    ```go
    --8<-- "examples/interview/pubsub/pubsub.go"
    ```

### 4 · Concurrent crawler {#s2-crawler}

```go
type Fetcher interface {
    Fetch(ctx context.Context, url string) (links []string, err error)
}
// Crawl fetches every page within depth links of start, each once, with at
// most workers fetches at a time, and returns each URL's fetch error.
func Crawl(ctx context.Context, start string, depth, workers int, f Fetcher) (map[string]error, error)
```

??? note "Tests: `crawl_test.go`"
    ```go
    --8<-- "examples/interview/crawl/crawl_test.go"
    ```

??? success "A solution"
    ```go
    --8<-- "examples/interview/crawl/crawl.go"
    ```

---

## S3 · Finish and explain {#s3-finish-and-explain}

20 minutes.

Spend ten minutes on one more problem, or finishing the second. Then answer the question out loud about one of your solutions, and compare with the model answer.

> Walk me through your solution. How do you know it has no races, no
> leaks, and stops promptly when something fails?

??? note "Model answer"
    1. **Races:** say what's shared and how it's protected. "Each goroutine
       writes only its own slice index, and the error is set once under
       `sync.Once`; everything else is local." Then: "and `go test -race`
       passes," which you ran.
    2. **Bounded:** "A semaphore of `limit` slots: never more than `limit`
       calls in flight, and the loop blocks instead of spawning."
    3. **Prompt stop:** "The first error cancels the shared context; calls
       in flight see `ctx.Done()`, and the loop stops starting new ones."
    4. **No leaks:** "Every goroutine I start is tracked by the WaitGroup,
       and I wait before returning; every channel has one closer. The tests
       run in a `synctest` bubble, which fails on a leftover goroutine."
    5. **What you'd change in production:** `errgroup.WithContext` with
       `SetLimit` does this in five lines; you wrote it by hand because the
       interviewer asked to see the mechanics.

## Wrap-up

Next: [Day 62 · Take-home: a small service from an empty folder](day-62.md).
