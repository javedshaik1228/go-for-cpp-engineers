# Day 16 · Context and deadlines

Yesterday's risk engine waits for its slowest checker and fails if any
checker fails. At checkout, neither is acceptable. Today the engine gets a
deadline, a cap on concurrent checks, a policy for signals that never
arrived, and hedged requests for a slow vendor. You also build a generic
worker pool that shuts down without panicking or leaking, and you prove "no
leaks" with goleak and a fake clock.

| | Session | What you do |
|---|---|---|
| S1 | [Learn](#s1-learn) | Context is a cancellation tree. Every blocking step needs a way out. Timers since Go 1.23. Fail open or fail closed |
| S2 | [Build](#s2-build) | Deadlines and policy |
| S3 | [Finish and explain](#s3-finish-and-explain) | Get today's tests green, then answer one question out loud |

**By the end of today** the risk engine respects a deadline and a fail-open or fail-closed policy, and you can draw a context tree.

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

## S1 · Learn {#s1-learn}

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
    | `WithCancelCause(parent)` (Go 1.20) | `cancel(err)`. `context.Cause(ctx)` returns `err` while `ctx.Err()` stays `Canceled` |
    | `WithTimeoutCause`, `WithDeadlineCause` (Go 1.21) | The same, with a cause for the deadline |
    | `WithoutCancel(parent)` (Go 1.21) | A child that keeps the parent's values but is never cancelled and has no deadline |
    | `AfterFunc(ctx, f)` (Go 1.21) | Runs `f` in its own goroutine once `ctx` is done. Returns a `stop` function |
    | `WithValue(parent, key, v)` | A child that carries one value |

    The conventions are short and universal:

    - `ctx` is the first parameter, named `ctx`. Never pass `nil`. Use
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
on the netpoller (Day 13) wakes up with an error instead of waiting for
bytes that will never come.

!!! example "Try it: a cancellation tree with a cause"
    A child deadline, then cancelling the root with
    `context.WithCancelCause`. Press **Run**, or **Edit** to change it
    first.

    ```go title="examples/tryit/day06-context/main.go"
    --8<-- "examples/tryit/day06-context/main.go"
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

### Fail open or fail closed

When a signal is missing, the engine still has to decide. Failing open
(allow on the signals that arrived) keeps revenue and accepts some fraud
risk. Failing closed (decline) is safe and turns away good customers.
`payd` decides by amount: below `FailClosedAt` (in minor units) it fails
open. At or above it, it declines with `Reason: "missing signals: vendor"`.
`Missing` and `Reason` are in the `Decision` so operations can see how often
the policy, not the score, made the call.

---

## S2 · Build {#s2-build}

20 minutes.

### Start

```sh
cd ~/code/payd
go get golang.org/x/sync@v0.25.0 go.uber.org/goleak@v1.3.0
course sync 16 .
go test ./...   # internal/risk and internal/workpool don't build yet
```

`go get` marks both modules `// indirect` until your code imports them. Run
`go mod tidy` once everything builds. If Day 15 isn't finished,
`course checkpoint 15 .` replaces your code with the Day 15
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

- Day 13's decision table still passes, with `Missing` empty.
- With `Timeout: 300ms` and a checker that takes 10s, `Evaluate` returns
  after exactly 300ms of fake time. The slow checker is in `Missing`, and
  the fast one's signal is in its slot.
- Policy, in this order: a missing signal with `Amount.Minor() >= FailClosedAt`
  declines with a non-empty `Reason`. Otherwise a score at or above
  `DeclineAt` declines. Otherwise allow. Below the threshold, missing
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
  tests, including any your Day 13 code leaks.

### Deadlines and policy {#s3-deadlines-and-policy}

Rewrite `Evaluate`. Derive `ctx` with `context.WithCancel(parent)`, or
`context.WithTimeout(parent, e.Timeout)` when a timeout is set, and
`defer cancel()`. Keep the results channel buffered to `n`. Replace the
`range` loop with one that receives at most `n` results and selects on
`ctx.Done()`. After it, `parent.Err() != nil` means the caller gave up:
return an error. Otherwise build `Missing` from the slots that never
arrived and apply the policy in one `switch`. Plain `go func()` launches are
fine for now. Nobody waits for them.

The test file also needs `Hedged`, so stub it to return `replicas[0]`.

```sh
go test -race -run 'TestEvaluate(Decision|Deadline|FailingChecker|CallerCancellation)' ./internal/risk
```

---

## S3 · Finish and explain {#s3-finish-and-explain}

20 minutes.

Finish today's build step until its tests pass. Then answer the question out loud, as you would to a colleague or an interviewer, in three or four minutes, and open the model answer to compare.

> What does cancelling a parent `context.Context` do, and what must every function that takes a `ctx` do?

??? note "Model answer"
    1. **Cancellation flows down the tree.** Cancelling a parent cancels every context derived from it. Children never cancel parents.
    2. **A context only signals.** Nothing stops by itself: code must watch `ctx.Done()` in its `select`s, pass `ctx` to every blocking call, and return `ctx.Err()`.
    3. **Always call `cancel`** from `WithCancel`, `WithTimeout` or `WithDeadline`, usually with `defer`, or the context's resources live until the parent ends.
    4. **Conventions:** `ctx` is the first parameter, never stored in a struct, and values in it are for request-scoped data, not optional arguments.

## Wrap-up

Next: [Day 17 · errgroup and hedging](day-17.md), which carries on from here.
