# Day 6 · Context, errgroup and leaks

Yesterday's risk engine waits for its slowest checker and fails if any
checker fails. At checkout, neither is acceptable. Today the engine gets a
deadline, a cap on concurrent checks, a policy for signals that never
arrived, and hedged requests for a slow vendor. You also build a generic
worker pool that shuts down without panicking or leaking, and you prove "no
leaks" with goleak and a fake clock.

| | Session | What you do |
|---|---|---|
| S1 | [Concepts](#s1-concepts) | `context` as a cancellation tree, errgroup, fan-out shapes |
| S2 | [Internals and gotchas](#s2-internals-and-gotchas) | Goroutine leaks and how to find them, `testing/synctest`, timers, hedging, shutdown |
| S3 | [Build: deadlines and policy](#s3-deadlines-and-policy) | Engine v2: a timeout, missing signals, fail open or fail closed |
| S4 | [Build: bounded concurrency and hedging](#s4-bounded-concurrency-and-hedging) | `MaxInFlight` with `SetLimit`, then `Hedged` |
| S5 | [Build: a worker pool](#s5-a-worker-pool) | `workpool.Pool[T]`: backpressure and a drain deadline |
| S6 | [Drill](#s6-drill) | A bounded worker pool that can't leak, out loud |

**By the end of today** `go test -race ./...` is green with goleak guarding
the `risk` and `workpool` packages, deadlines are tested to the millisecond
in fake time that runs in microseconds, and you can write a leak-free
bounded worker pool from memory.

| C++ you know | Go you'll use today |
|---|---|
| `std::stop_source`, `std::stop_token` | `context.WithCancel`, `ctx.Done()` |
| `std::stop_callback` | `context.AfterFunc` |
| A deadline passed down by hand | `context.WithTimeout`, carried by `ctx` |
| A thread pool with a bounded queue | `errgroup.SetLimit`, or a small `workpool.Pool` |
| `std::jthread` joining in its destructor | `Close(ctx)` with a drain deadline |
| LeakSanitizer, for memory | goleak, for goroutines |
| A clock interface injected for tests | `testing/synctest`'s fake clock, with nothing injected |

---

## S1 · Concepts {#s1-concepts}

20 minutes. Read, and run the snippets that look surprising.

### Context is a cancellation tree

<div class="illo" data-illo="ctx-tree"></div>

Contexts form a tree that burns like a fuse. Cancelling a context, or
reaching its deadline, cancels everything below it and nothing above it.

??? info "What's happening"
    A `context.Context` carries three things down a call chain: a cancellation
    signal, an optional deadline, and request-scoped values. Every derived
    context is a child of the one it came from. Cancelling a context cancels its
    whole subtree, never its parent, and a child's deadline is the earlier of
    its own and its parent's.

    ```go
    type Context interface {
        Deadline() (deadline time.Time, ok bool)
        Done() <-chan struct{} // closed on cancellation or at the deadline
        Err() error            // nil, context.Canceled or context.DeadlineExceeded
        Value(key any) any
    }
    ```

    === "C++"

        ```cpp
        void check(std::stop_token st, const Request& req) {
            std::stop_callback cb(st, [&] { conn.cancel(); }); // runs on request_stop()
            while (!st.stop_requested()) {
                // ... one step of work
            }
        }

        std::jthread t(check, std::cref(req)); // request_stop() and join() in ~jthread
        // A deadline? Another thread or a timer that calls t.request_stop().
        ```

    === "Go"

        ```go
        func check(ctx context.Context, req Request) error {
            stop := context.AfterFunc(ctx, conn.Cancel) // runs once ctx is done (Go 1.21)
            defer stop()
            for ctx.Err() == nil {
                // ... one step of work
            }
            return ctx.Err()
        }

        ctx, cancel := context.WithTimeout(parent, 300*time.Millisecond)
        defer cancel()
        err := check(ctx, req)
        ```

    The constructors you'll use:

    | Function | Gives you |
    |---|---|
    | `WithCancel(parent)` | A child, and a `cancel` function |
    | `WithTimeout(parent, d)`, `WithDeadline(parent, t)` | A child that cancels itself at the deadline |
    | `WithCancelCause(parent)` (Go 1.20) | `cancel(err)`; `context.Cause(ctx)` returns `err` while `ctx.Err()` stays `Canceled` |
    | `WithTimeoutCause`, `WithDeadlineCause` (Go 1.21) | The same, with a cause for the deadline |
    | `WithoutCancel(parent)` (Go 1.21) | A child that keeps the parent's values but is never cancelled and has no deadline |
    | `AfterFunc(ctx, f)` (Go 1.21) | Runs `f` in its own goroutine once `ctx` is done; returns a `stop` function |
    | `WithValue(parent, key, v)` | A child that carries one value |

    The conventions are short and universal:

    - `ctx` is the first parameter, named `ctx`. Never pass `nil`; use
      `context.TODO()` while plumbing is unfinished.
    - Don't store a request's context in a struct: the struct outlives the
      request. Today's pool keeps one, but it's the pool's own lifetime, created
      in `New`, not a caller's.
    - Always call `cancel`, normally with `defer cancel()` on the next line.
      Until you do, the child's timer and its registration in the parent stay
      alive. `go vet`'s `lostcancel` check reports a forgotten one.
    - Values are for request-scoped data that crosses API boundaries, such as a
      trace ID or the authenticated merchant. Never optional parameters. Keys are
      unexported types, so packages can't collide.
    - Cancellation is cooperative. Nothing stops a goroutine that doesn't check
      `ctx.Done()` or pass `ctx` to calls that do.

    A request-scoped value looks like this:

    ```go
    type traceIDKey struct{} // unexported: no other package can produce this key

    func WithTraceID(ctx context.Context, id string) context.Context {
        return context.WithValue(ctx, traceIDKey{}, id)
    }

    func TraceID(ctx context.Context) (string, bool) {
        id, ok := ctx.Value(traceIDKey{}).(string)
        return id, ok
    }
    ```

    `Value` walks up the chain of parents until it finds the key, so a lookup
    costs one step per layer. That's fine for a handful of values, and one more
    reason not to use a context as a general-purpose map.

    Why a forgotten `cancel` matters: `WithCancel` and `WithTimeout` register the
    child with its parent. Cancelling the parent closes its `Done` channel and
    cancels every registered child, recursively. Cancelling a child removes it
    from the parent. Skip the `cancel` under a long-lived parent, such as a
    server's base context, and every child stays registered, with its timer,
    until the server stops.

### Every blocking step needs a way out

A context helps only where code looks at it. There are three places to make
it look:

```go
// 1. Channel operations: pair each one with ctx.Done().
select {
case out <- v:
case <-ctx.Done():
    return ctx.Err()
}

// 2. Calls that take a context: pass yours on, never context.Background().
req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, body)
rows, err := db.QueryContext(ctx, query, args...)

// 3. Loops of CPU work: check between steps.
for _, item := range batch {
    if err := ctx.Err(); err != nil {
        return err
    }
    process(item)
}
```

Network calls that take a context abort the I/O when it ends (the HTTP
client, for example, closes or resets the connection), so a goroutine parked
on the netpoller (Day 5) wakes up with an error instead of waiting for
bytes that will never come.

!!! example "Try it: a cancellation tree with a cause"
    A child deadline, then cancelling the root with
    `context.WithCancelCause`. Press **Run**, or **Edit** to change it
    first.

    ```go title="examples/tryit/day06-context/main.go"
    --8<-- "examples/tryit/day06-context/main.go"
    ```

### errgroup

`golang.org/x/sync/errgroup` is a `WaitGroup` plus errors plus, optionally,
cancellation and a concurrency limit:

```go
g, ctx := errgroup.WithContext(ctx) // ctx is cancelled on the first error, or when Wait returns
g.SetLimit(8)                       // at most 8 running; g.Go blocks for a free slot
results := make([]Result, len(jobs))
for i, j := range jobs {
    if ctx.Err() != nil {
        break // something failed: stop launching
    }
    g.Go(func() error {
        r, err := process(ctx, j)
        if err != nil {
            return fmt.Errorf("job %d: %w", i, err)
        }
        results[i] = r // indexed writes: no channel, no lock
        return nil
    })
}
if err := g.Wait(); err != nil { // waits for every task, returns the first error
    return nil, err
}
```

- The zero `errgroup.Group` works: no limit, no cancellation.
- `Go` blocks while the limit is reached. `TryGo` returns `false` instead.
- `Wait` returns only the first error. To report all of them, record them
  yourself and `errors.Join` them.
- A panic in a task isn't recovered. It crashes the process like a panic in
  any goroutine; v0.25.0 deliberately doesn't carry panics over to `Wait`.

| | `sync.WaitGroup` | `errgroup.Group` |
|---|---|---|
| Errors | Yours to collect | `Wait` returns the first one |
| Cancellation | Yours to wire up | `WithContext` cancels on the first error |
| Concurrency limit | None | `SetLimit`, `TryGo` |
| Lives in | The standard library | `golang.org/x/sync` |

### Three shapes of concurrent work

- **Fan-out, fan-in.** Start N, gather N. Day 5's `Evaluate`. Results go
  into a slice by index, or onto a channel tagged with their index.
- **Bounded parallelism.** The same, at most K at a time: `SetLimit`, or a
  fixed set of K workers reading jobs from a channel, as in today's pool.
- **Pipelines.** Stages joined by channels. Each stage closes its output
  when its input is drained, and every stage selects on `ctx.Done()` so the
  whole pipeline unwinds when the consumer stops reading.

### Why the engine uses errgroup only as a limiter

In `Evaluate`, a checker that fails doesn't fail the evaluation. It's a
missing signal: data for the policy. So every task returns `nil`. The engine
doesn't use `WithContext`, because its own timeout context does the
cancelling. It doesn't call `Wait` either: the collector stops at the
deadline, and the stragglers (and the launcher, Hint 2) exit by themselves
because their context is cancelled and the results channel has room for
them. What's left of
errgroup is `SetLimit`'s semaphore, and using only that part is fine. A
buffered channel of tokens would do the same job.

---

## S2 · Internals and gotchas {#s2-internals-and-gotchas}

20 minutes.

### Goroutine leaks

<div class="illo" data-illo="leak-comic"></div>

A goroutine blocked on a channel nobody will touch again is never collected.
Return early from a fan-out without telling the workers, and every one still
sending stays in memory forever.

??? info "What's happening"
    A goroutine that blocks forever is never collected: not on a channel nobody
    will touch again, a lock nobody will release, or a read with no deadline.
    Its stack stays, and so does everything the stack references. Under load, a
    leak per request is a memory leak with a slow fuse, and a goroutine count
    that only goes up.

    The Go 1.26 release notes introduce the new leak profile with the classic
    case. Here's a `payd`-shaped version: fan out, gather on an unbuffered
    channel, and return early on the first error.

    ```go
    // feesFor looks up fee schedules for a batch of merchants in parallel.
    func feesFor(ids []merchant.ID) (map[merchant.ID]Fee, error) {
        type reply struct {
            id  merchant.ID
            fee Fee
            err error
        }
        replies := make(chan reply) // unbuffered: each send waits for a receive
        for _, id := range ids {
            go func() {
                fee, err := lookupFee(id)
                replies <- reply{id, fee, err}
            }()
        }
        fees := make(map[merchant.ID]Fee, len(ids))
        for range ids {
            r := <-replies
            if r.err != nil {
                return nil, r.err // every sender still running now blocks forever
            }
            fees[r.id] = r.fee
        }
        return fees, nil
    }
    ```

    Two fixes, in increasing order of quality:

    1. `make(chan reply, len(ids))`. Every sender has a slot and exits. The
       remaining lookups still run to completion, though: nothing tells them to
       stop.
    2. Pass a context and let errgroup cancel the siblings:

        ```go
        func feesFor(ctx context.Context, ids []merchant.ID) (map[merchant.ID]Fee, error) {
            g, ctx := errgroup.WithContext(ctx)
            fees := make([]Fee, len(ids))
            for i, id := range ids {
                g.Go(func() error {
                    fee, err := lookupFee(ctx, id) // returns early once a sibling has failed
                    fees[i] = fee
                    return err
                })
            }
            if err := g.Wait(); err != nil {
                return nil, err
            }
            out := make(map[merchant.ID]Fee, len(ids))
            for i, id := range ids {
                out[id] = fees[i]
            }
            return out, nil
        }
        ```

    The usual leak sources: a send nobody receives, a receive or `range` on a
    channel nobody closes, a job that ignores `ctx`, network I/O without a
    deadline, and one goroutine per item in an unbounded loop.

### Finding leaks

- **In tests: goleak.** `func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }`
  fails the package if any goroutine, other than the runtime's and the
  testing package's, is still running after the last test. It retries
  briefly, so goroutines that are just about to exit don't make it flaky.
  `goleak.VerifyNone(t)` checks a single test, but not alongside
  `t.Parallel` tests.
- **In production: count, then dump.** Export the goroutine count
  (`runtime.NumGoroutine`, or `/sched/goroutines:goroutines` from
  `runtime/metrics`). A count that rises with traffic and never comes back
  down is the signal. Then take a dump from `/debug/pprof/goroutine?debug=2`
  (Day 8 adds the endpoint): every goroutine's stack and wait reason, with
  the minutes it has waited for long waits. Thousands parked on the same
  `chan send` line is your leak.
- **Optionally, in Go 1.26:** building with `GOEXPERIMENT=goroutineleakprofile`
  adds a `goroutineleak` profile that uses the GC to find goroutines
  blocked on something no running goroutine can reach. It's an experiment;
  nothing in the course depends on it.

### testing/synctest

`testing/synctest` became stable in Go 1.25. `synctest.Test(t, f)` runs `f`
in a **bubble**: goroutines started inside belong to it, and the `time`
package uses a fake clock that starts at midnight UTC on 2000-01-01. Time
advances only when every goroutine in the bubble is **durably blocked**, and
then jumps straight to the next timer. `synctest.Wait()` blocks until every
other goroutine in the bubble is durably blocked: the "let everything
settle" you'd otherwise fake with a sleep.

```go
synctest.Test(t, func(t *testing.T) {
    start := time.Now()
    d, err := e.Evaluate(t.Context(), req) // Timeout 300ms; one checker takes 10s
    // ...
    if time.Since(start) != 300*time.Millisecond { // exact: the clock jumps to the deadline
        t.Errorf("took %v", time.Since(start))
    }
})
```

That's how today's tests assert "exactly 300ms", "exactly 80ms" and "exactly
400ms" and still finish in microseconds.

Durably blocking: channel operations and `select` on channels created inside
the bubble, `time.Sleep`, `sync.Cond.Wait`, and `sync.WaitGroup.Wait` when
`Add` or `Go` was called inside the bubble. **Not** durably blocking:
locking a `sync.Mutex`, network I/O and system calls, because something
outside the bubble could unblock them. Blocking on a channel created outside
the bubble doesn't count either, and touching a bubble's channel from
outside panics. `Test` also waits for every goroutine in the bubble to exit,
and fails if they deadlock, so a goroutine leaked inside a bubble fails the
test even without goleak.

!!! warning "C++ instinct"
    In C++ you'd inject a clock interface everywhere to test timeouts. Go code
    under `synctest` just calls `time.Now`, `time.NewTimer` and
    `context.WithTimeout`, and the bubble fakes them all. Don't add a clock
    parameter for testability.

!!! example "Try it: a 30-second timeout in no time"
    Inside a `synctest` bubble the clock is fake, so the timeout path is
    tested instantly. Press **Run**, or **Edit** to change it first.

    ```go title="examples/tryit/day06-synctest/main_test.go"
    --8<-- "examples/tryit/day06-synctest/main_test.go"
    ```

### Timers since Go 1.23

Two changes apply to modules that declare `go 1.23` or later. Timers and
tickers that nothing references are garbage-collected even if nobody
stopped them. And timer channels are synchronous, so once `Stop` or `Reset`
returns, no stale value can arrive. `time.After` in a loop is therefore no
longer a leak. It still allocates a timer per iteration, and in a `select`
loop it's an idle timeout that restarts with every message, not a deadline.
For a deadline, use a context or one `time.NewTimer`. `Static` and `Hedged`
still `defer timer.Stop()`: not required for collection any more, but it
releases the timer at once.

### Hedged requests

A hedge attacks tail latency. Send the request; if no answer has arrived
after a delay, send a second copy to another replica, take whichever answers
first, and cancel the other.

- **Only for idempotent calls**: a risk check, a read. Never a charge or
  anything else that moves money: two winners mean two charges.
- **It costs load.** Budget it. Hedging only after about the p95 latency
  means roughly 5% of requests send a second copy. A fixed `after` is the
  simple version; production systems often track the percentile.
- **Cancel the losers and let them exit**: a derived context with
  `defer cancel()`, and an answers channel buffered to the number of
  replicas.
- A replica that **fails fast** should start the next one at once, not wait
  out the delay.

### Fail open or fail closed

When a signal is missing, the engine still has to decide. Failing open
(allow on the signals that arrived) keeps revenue and accepts some fraud
risk. Failing closed (decline) is safe and turns away good customers.
`payd` decides by amount: below `FailClosedAt` (in minor units) it fails
open; at or above it, it declines with `Reason: "missing signals: vendor"`.
`Missing` and `Reason` are in the `Decision` so operations can see how often
the policy, not the score, made the call.

### Shutting down a pool without "send on closed channel"

`Submit` sends on `jobs`. `Close` has to close `jobs` eventually, so the
workers' `range` loops end. If `Close` closes it while a `Submit` is about to
send, the send panics. Today's pool closes in three steps:

1. **Close `done`.** Every `Submit` blocked on a full queue wakes up, returns
   `ErrClosed` and releases its read lock.
2. **Take `intake.Lock()`.** `Submit` holds `intake.RLock()` while it checks
   `done` and sends, so once `Close` holds the write lock no send is in
   flight, and every later `Submit` sees `done` closed.
3. **Close `jobs`**, and unlock. The workers drain the queue and exit.

Swap steps 1 and 2 and `Close` waits behind any `Submit` that's blocked on a
full queue while holding its read lock, forever if the workers are stuck
too. The `RWMutex` is there for its shape, not for speed: many `Submit`
calls may send at once (shared), and `Close` needs all of them out
(exclusive).

!!! info "Internals"
    A pending `Lock` on an `RWMutex` blocks new `RLock` calls, so a stream of
    new `Submit` calls can't starve `Close`; they queue behind it. Correctness
    comes from the order: `done` is closed before the write lock is taken, so
    any `Submit` that gets the read lock afterwards sees it and never sends.

---

## S3–S5 · Build {#s3-s5-build}

About 60 minutes: one session per step below.

### Start

```sh
cd ~/code/payd
go get golang.org/x/sync@v0.25.0 go.uber.org/goleak@v1.3.0
"$COURSE/scripts/sync-tests.sh" 06 .
go test ./...   # internal/risk and internal/workpool don't build yet
```

`go get` marks both modules `// indirect` until your code imports them; run
`go mod tidy` once everything builds. If Day 5 isn't finished,
`"$COURSE/scripts/checkpoint.sh" 05 .` replaces your code with the Day 5
solution. Commit first: it overwrites files.

### The API to implement

Package `internal/risk`: `Request`, `Signal`, `Checker`, `Func` and `Static`
are unchanged. `Decision` and `Engine` grow, and `Hedged` is new. Package
`internal/workpool` is new.

```go
// internal/risk
type Decision struct {
    Allow   bool
    Score   int      // the highest score among the signals that arrived
    Signals []Signal // in Engine.Checkers order; a zero Signal where one is missing
    Missing []string // checkers that failed or missed the deadline, in checker order
    Reason  string   // why it was declined
}

type Engine struct {
    Checkers     []Checker
    DeclineAt    int
    Timeout      time.Duration // bounds one evaluation; 0 means only the caller's deadline
    MaxInFlight  int           // cap on concurrent checks; 0 means no cap
    FailClosedAt int64         // minor units: decline if a signal is missing and the amount is at least this
}

func (e *Engine) Evaluate(parent context.Context, req Request) (Decision, error)

func Hedged(name string, after time.Duration, replicas ...Checker) Checker

// internal/workpool
var ErrClosed = errors.New("workpool: closed")

type Pool[T any] struct{ /* unexported fields */ }

func New[T any](workers, queue int, handle func(context.Context, T)) *Pool[T]
func (p *Pool[T]) Submit(ctx context.Context, job T) error
func (p *Pool[T]) Close(ctx context.Context) error
```

Rules the tests check:

- Day 5's decision table still passes, with `Missing` empty.
- With `Timeout: 300ms` and a checker that takes 10s, `Evaluate` returns
  after exactly 300ms of fake time. The slow checker is in `Missing`, and
  the fast one's signal is in its slot.
- Policy, in this order: a missing signal with `Amount.Minor() >= FailClosedAt`
  declines with a non-empty `Reason`; otherwise a score at or above
  `DeclineAt` declines; otherwise allow. Below the threshold, missing
  signals don't block the payment.
- A failing checker is a missing signal, not an error. `Evaluate` returns an
  error (wrapping `context.Canceled` or `DeadlineExceeded`) only when the
  caller's own context ends.
- `MaxInFlight: 3` with 10 checks of 100ms each: peak concurrency is
  exactly 3, and the whole evaluation takes exactly 400ms.
- `Hedged`: a primary that answers before `after` is the only call made. A
  slow primary gets a backup at `after`, the answer arrives at `after` plus
  the backup's latency (exactly 80ms in the test), and the primary sees its
  context cancelled. A failing primary starts the backup immediately. If
  every replica fails, `Check` returns an error. The `Signal.Checker` it
  returns is the hedge's name.
- `workpool`: 40 jobs on 4 workers all run, with peak concurrency 4. `Submit`
  on a full pool blocks until its context ends (exactly 1s). `Submit` after
  `Close` returns `ErrClosed`, and a second `Close` returns `nil`. `Close`
  releases a blocked `Submit` with `ErrClosed`. `Close` with a 5s deadline
  returns `DeadlineExceeded` after exactly 5s, having cancelled the 2 running
  jobs and never started the 4 queued ones. Fifty rounds of concurrent
  `Submit` and `Close` neither race nor panic.
- Both packages run goleak in `TestMain`: no goroutine may outlive the
  tests, including any your Day 5 code leaks.

### S3 · Deadlines and policy {#s3-deadlines-and-policy}

Rewrite `Evaluate`. Derive `ctx` with `context.WithCancel(parent)`, or
`context.WithTimeout(parent, e.Timeout)` when a timeout is set, and
`defer cancel()`. Keep the results channel buffered to `n`. Replace the
`range` loop with one that receives at most `n` results and selects on
`ctx.Done()`. After it, `parent.Err() != nil` means the caller gave up:
return an error. Otherwise build `Missing` from the slots that never
arrived and apply the policy in one `switch`. Plain `go func()` launches are
fine for now; nobody waits for them.

The test file also needs `Hedged`, so stub it to return `replicas[0]`.

```sh
go test -race -run 'TestEvaluate(Decision|Deadline|FailingChecker|CallerCancellation)' ./internal/risk
```

### S4 · Bounded concurrency and hedging {#s4-bounded-concurrency-and-hedging}

Add `MaxInFlight` with an `errgroup.Group` and `SetLimit`. Launch from a
separate goroutine that stops once `ctx` is done (Hint 2 says why). Then
write `Hedged`: start `replicas[0]`, start the next replica when a timer
fires or the current one fails, return the first success under the hedge's
name, and cancel the rest on the way out. Put the comment about idempotency
on it.

```sh
go test -race -run 'Bounds|Hedged' ./internal/risk
```

### S5 · A worker pool {#s5-a-worker-pool}

Write `internal/workpool/pool.go`: `workers` goroutines started with
`wg.Go`, each ranging over a `jobs` channel of capacity `queue`; a pool
context, cancelled only by a hard stop, handed to every job; `Submit` with
backpressure; `Close` with the three steps from S2 inside a `sync.Once`,
then a drain that races the workers against `ctx`.

```sh
go test -race ./...
go mod tidy
golangci-lint run
```

**Stretch.** Derive the engine's context with `context.WithTimeoutCause`
and read `context.Cause(ctx)` after the collector loop, so `Decision.Reason`
can say "deadline" when the engine's own timeout cut checks short, and the
error can say "caller cancelled" when the parent ended first. Or add a
per-checker timeout, so one slow vendor can't spend the whole budget.
There are no course tests for either: write a synctest test first.

??? example "Today's tests"

    === "engine_test.go"

        ```go
        --8<-- "solutions/day06/internal/risk/engine_test.go"
        ```

    === "pool_test.go"

        ```go
        --8<-- "solutions/day06/internal/workpool/pool_test.go"
        ```

??? tip "Hint 1: stopping at the deadline"
    A bare `break` inside `select` only leaves the `select`. Label the loop:

    ```go
    collect:
        for received := 0; received < n; received++ {
            select {
            case r := <-results:
                // record r.sig at r.i, or skip it if r.err != nil
            case <-ctx.Done():
                break collect
            }
        }
    ```

    Then `parent.Err()` tells the caller giving up apart from the engine's
    own timeout, which `ctx.Err()` alone can't.

??? tip "Hint 2: why the launcher is its own goroutine"
    With a limit set, `g.Go` blocks until a slot frees up. Launch from
    `Evaluate`'s goroutine and, with 10 checks and a limit of 3, it sits in
    `g.Go` instead of collecting results or watching the deadline. Launch
    from `go func() { for i, c := range e.Checkers { ... } }()`, return from
    it as soon as `ctx.Err() != nil`, and have each task return `nil`.

??? tip "Hint 3: hedging without leaks"
    Derive `ctx, cancel := context.WithCancel(ctx)` and `defer cancel()`, so
    returning cancels every loser. Buffer the answers channel to
    `len(h.replicas)`, so a loser can always deliver and exit. Track `next`
    (the next replica to start) and `pending` (started, not answered), and
    `timer.Reset(h.after)` after each start. Return an error when nothing is
    pending and nothing is left to start.

??? tip "Hint 4: closing the pool safely"
    Inside `closeOnce.Do`: `close(p.done)`, then `p.intake.Lock()`, then
    `close(p.jobs)`, then unlock. After it, wait for the workers in a goroutine
    that closes a `drained` channel, and `select` on `drained` and
    `ctx.Done()`. On the deadline, cancel the pool context, wait for
    `drained`, and return `ctx.Err()`. Workers skip queued jobs once the pool
    context is cancelled.

??? success "Reference solution"

    === "engine.go"

        ```go
        --8<-- "solutions/day06/internal/risk/engine.go"
        ```

    === "pool.go"

        ```go
        --8<-- "solutions/day06/internal/workpool/pool.go"
        ```

    === "go.mod"

        ```text
        --8<-- "solutions/day06/go.mod"
        ```

Commit when it's green:

```sh
git add -A && git commit -m "Day 6: deadlines, hedging, worker pool"
```

---

## S6 · Drill {#s6-drill}

20 minutes. Set the timer, answer out loud as if to an interviewer (aim
for 3–4 minutes), then open the model answer and compare.

> Implement or describe a bounded worker pool that runs N jobs with at most
> K in flight, stops early on the first failure or a timeout, and can't leak
> goroutines. What are the failure modes?

??? note "Model answer"
    **What's being tested.** Whether you write concurrent Go that stays
    correct under failure (bounded, cancellable and leak-free), and whether
    you name the failure modes before the interviewer points at them.

    **Senior-level outline.**

    1. **The fail-fast case is errgroup.** `errgroup.WithContext` plus
       `SetLimit(K)`. Every job takes the group's `ctx` and honors it. `Wait`
       returns the first error after every job has returned.
    2. **Results by index, or a buffered channel.** Write into a pre-sized
       slice, one element per job, or send on a channel with capacity N.
       Never an unbuffered channel combined with an early return.
    3. **The producer stops too.** Check `ctx.Err()` before each `g.Go`, or
       `select` on `ctx.Done()` when feeding a channel, so a failure stops
       new work and not just running work.
    4. **A timeout is the same path.** `context.WithTimeout` on the parent:
       `ctx.Done()` fires, jobs return, `Wait` returns.
    5. **Leak sources.** Sends nobody receives, receives on channels nobody
       closes, jobs that ignore `ctx`, I/O without deadlines, and unbounded
       goroutine-per-item loops.
    6. **The long-lived variant.** K workers ranging over a bounded queue,
       `Submit(ctx)` for backpressure, and `Close` that stops intake, drains,
       and cancels at a deadline, without "send on closed channel" (a `done`
       channel plus a lock, or never closing the jobs channel at all).
    7. **Prove it.** `goleak.VerifyTestMain`, `-race`, and `synctest` for
       deadlines without sleeps.

    **Follow-ups to expect.**

    - *"errgroup or `WaitGroup.Go`?"* `WaitGroup` when tasks can't fail, or
      when you collect errors yourself; errgroup for first error,
      cancellation and a limit in one type.
    - *"What happens to in-flight work on cancel?"* Nothing, unless it
      checks `ctx`. Cancellation is a request. Jobs that ignore it run to
      completion, and `Wait` waits for them.
    - *"How do you collect every error?"* Have tasks return `nil`, record
      errors by index, and `errors.Join` them after `Wait`.
    - *"What if a job panics?"* The process crashes: errgroup doesn't
      recover. If one bad job mustn't take the service down, recover inside
      the task and convert the panic to an error, keeping the stack
      (`debug.Stack`) in it.

    **C++ comparison worth saying.** In C++ this is a pool of K threads, a
    bounded queue, a `std::stop_source` per batch and a future per job. In
    Go, goroutines are cheap enough that you bound concurrency, not threads:
    start a goroutine per job and let a semaphore (`SetLimit`) decide how
    many run. Cancellation is one `ctx` passed everywhere instead of a
    `stop_token` threaded through by hand.

    **Where it comes up.** It's the bounded worker pool item on the
    [interview checklist](../interview/index.md), and one of the most common
    senior Go live-coding rounds: "process these N jobs, at most K at a time,
    stop on the first error". Expect `-race` and a leak question in the same
    breath.

---

## Wrap-up

**Interview checklist items covered today:** a bounded worker pool that
can't leak, and the fan-out half of the 5-minute scatter-gather walkthrough
(bounded fan-out under a deadline, hedging only idempotent reads). See the
[interview checklist](../interview/index.md).

**Further reading** (all free and official):

- [Go Concurrency Patterns: Context](https://go.dev/blog/context) and the
  [`context` package docs](https://pkg.go.dev/context)
- [`errgroup` package docs](https://pkg.go.dev/golang.org/x/sync/errgroup)
- [Testing concurrent code with testing/synctest](https://go.dev/blog/synctest)
  (written for the Go 1.24 experiment; the stable API replaces
  `synctest.Run` with `synctest.Test`), [Testing Time (and other asynchronicities)](https://go.dev/blog/testing-time),
  and the [`testing/synctest` package docs](https://pkg.go.dev/testing/synctest)
- [`goleak` package docs](https://pkg.go.dev/go.uber.org/goleak)
- [Go 1.26 release notes](https://go.dev/doc/go1.26), for the experimental
  goroutine leak profile
- [Go Concurrency Patterns: Pipelines and cancellation](https://go.dev/blog/pipelines)

**New rows for the [C++ → Go reference](../reference/index.md):**
`std::stop_token` → `context.Context`; a thread pool →
`errgroup.SetLimit` or a small worker pool; `std::jthread` joining in its
destructor → `Close(ctx)` with a drain deadline.
