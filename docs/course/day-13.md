# Day 13 · Goroutines

Over the next three days `payd` stops being single-threaded. The ledger's
`MemStore` gets the lock it has been missing, with a test that fails under
`-race` without it. And a new `risk` package asks several fraud checkers at
once, and combines their answers. Underneath sits the part of the runtime
that replaces your thread pools and event loops: the scheduler.

| | Session | What you do |
|---|---|---|
| S1 | [Learn](#s1-learn) | A goroutine is a call that runs on its own. Cheaper than threads, more general than coroutines. Growable stacks. The race detector |
| S2 | [Build](#s2-build) | A race-free ledger |
| S3 | [Finish and explain](#s3-finish-and-explain) | Get today's tests green, then answer one question out loud |

**By the end of today** the ledger survives 40 goroutines posting at once under `-race`, and you can say what a goroutine costs.

| C++ you know | Go you'll use today |
|---|---|
| `std::thread`, `std::async`, `std::future` | `go f()`: a goroutine, with no handle |
| C++20 coroutines (stackless, `co_await`) | Goroutines with growable stacks, which can block anywhere |
| A thread pool with a work queue | The runtime scheduler (G, M, P) |
| An epoll or Boost.Asio event loop | Blocking-style code on the netpoller |
| `std::latch`, `thread::join` | `sync.WaitGroup`, `wg.Go` |
| A mutex, a condition variable and a `std::deque` | Channels and `select` |
| `std::shared_mutex` | `sync.RWMutex` (Day 19 goes deeper) |
| ThreadSanitizer (`-fsanitize=thread`) | `go test -race` |

---

## S1 · Learn {#s1-learn}

20 minutes. Read, and run the snippets that look surprising.

### A goroutine is a call that runs on its own

`go f(x)` evaluates `f` and `x` right away, starts the call concurrently and
returns at once. There's no handle: you can't join a goroutine, cancel it,
read its return value or ask whether it's still running. Everything
`std::thread` and `std::future` gave you becomes an explicit choice:

- results come back on a channel, or into memory you synchronize.
- completion is a `sync.WaitGroup` (or errgroup, Day 16).
- cancellation is a `context.Context` the goroutine checks (Day 16).
- a panic that isn't recovered inside that goroutine kills the process.

=== "C++"

    ```cpp
    std::vector<std::future<Signal>> futures;
    for (auto& c : checkers) {
        futures.push_back(std::async(std::launch::async,
            [&c, &req] { return c->check(req); }));  // usually a thread each
    }
    std::vector<Signal> signals;
    for (auto& f : futures) signals.push_back(f.get()); // join, and rethrow
    ```

=== "Go"

    ```go
    signals := make([]Signal, len(checkers))
    errs := make([]error, len(checkers))
    var wg sync.WaitGroup
    for i, c := range checkers {
        wg.Go(func() { // Add(1), go, defer Done(), in one call (Go 1.25)
            signals[i], errs[i] = c.Check(ctx, req) // each goroutine owns one element
        })
    }
    wg.Wait() // every Done happens before Wait returns: the writes are visible
    ```

Different goroutines writing different elements of one slice is not a race:
each element is its own memory location. `wg.Wait` returning is what makes
those writes visible to the caller, the same happens-before reasoning you
use in C++.

### Cheaper than threads, more general than coroutines

| | `std::thread` | C++20 coroutine | Goroutine |
|---|---|---|---|
| Stack | Fixed, reserved up front (commonly 8 MiB on Linux) | None: the frame lives on the heap | Growable, starts at 2 KiB |
| Created by | The kernel | `operator new` for the frame | The runtime, in user space |
| Suspends | Anywhere (the kernel preempts it) | Only at `co_await`, only that frame | At any blocking operation, at any call depth |
| Scheduled by | The OS | Your executor | The Go runtime, on `GOMAXPROCS` threads |
| A blocking call inside | Blocks that thread | Blocks the executor's thread | Parks only that goroutine (file I/O and cgo differ: S2) |

The practical consequence is that Go has no function coloring. There's no
`async` version of a function and no `co_await` at every level of the call
chain. `Check` is ordinary blocking code, and the caller decides whether it
runs concurrently by writing `go`.

### Growable stacks

A goroutine starts with a 2 KiB stack (the runtime minimum, though it may
start new goroutines at the average size it has observed). Every function
prologue compares the stack pointer with a guard. When the next frame
doesn't fit, `runtime.morestack` allocates a new contiguous stack, typically
twice the size. It copies the old one over, and updates the pointers into
it. The GC shrinks stacks that are mostly unused. The limit is 1 GB on
64-bit platforms.

Copying works because the runtime knows where every pointer into a stack
lives, and escape analysis (Day 10) keeps heap objects from pointing into
one. The result: a parked goroutine costs a few kilobytes, and a hundred
thousand of them is routine.

### The race detector

`-race` rebuilds your code with every memory access instrumented and links
ThreadSanitizer's runtime, the same engine as Clang's `-fsanitize=thread`.
It tracks happens-before with vector clocks and reports two accesses to one
location, at least one a write, with no ordering between them. It finds
races only on paths that actually run, so it's only as good as your tests'
concurrency. The Go docs put the cost at 5–10x memory and 2–20x execution
time for a typical program. Run it in tests and CI, not in production
builds.

Without the mutex, today's ledger test produces reports like this one
(trimmed: your paths and line numbers will differ):

```text
==================
WARNING: DATA RACE
Read at 0x00c00021e000 by goroutine 27:
  runtime.growslice()
  github.com/you/payd/internal/ledger.(*MemStore).Post()
      .../internal/ledger/memstore.go:126
  github.com/you/payd/internal/ledger_test.TestMemStoreConcurrentPosts.func1()
      .../internal/ledger/concurrency_test.go:23
Previous write at 0x00c00021e000 by goroutine 34:
  github.com/you/payd/internal/ledger.(*MemStore).Post()
      .../internal/ledger/memstore.go:126
  ...
Goroutine 27 (running) created at:
  sync.(*WaitGroup).Go()
  ...
==================
```

That's two writers appending to the same account's postings. Expect several
reports (the count varies from run to run) and a `FAIL`. Some runs die
earlier with `fatal error: concurrent map writes` (or `concurrent map read
and map write`), the map's own cheap check: it works without `-race`, and
`recover` can't catch it.

---

## S2 · Build {#s2-build}

20 minutes.

### Start

```sh
cd ~/code/payd
course sync 13 .
go test -race ./internal/ledger   # TestMemStoreConcurrentPosts fails: a data race
go test ./...                     # internal/risk doesn't build yet: no package code
```

If Day 12 isn't finished, `course checkpoint 12 .` replaces your
code with the Day 12 solution so you start from green. Commit first: it
overwrites files.

### The API to implement

Package `internal/ledger` keeps its API. `MemStore` becomes safe for
concurrent use. Package `internal/risk` is new:

```go
// internal/ledger
type MemStore struct {
    mu sync.RWMutex // new: guards every field below
    // accounts, entryIDs, now: unchanged
}

// internal/risk
type Request struct {
    PaymentID  string
    MerchantID string
    Amount     money.Amount
    Source     string // opaque card token; payd never sees card numbers
}

type Signal struct {
    Checker string
    Score   int // 0 (looks fine) to 100 (certainly fraud)
    Reason  string
}

type Checker interface {
    Name() string
    Check(ctx context.Context, req Request) (Signal, error) // returns promptly once ctx is cancelled
}

func Func(name string, fn func(context.Context, Request) (Signal, error)) Checker // like http.HandlerFunc

type Static struct { // a fake for tests and local runs
    ID    string
    Score int
    Delay time.Duration // wait this long first, unless ctx is cancelled
    Err   error         // returned instead of a Signal when set
}

func (s Static) Name() string
func (s Static) Check(ctx context.Context, _ Request) (Signal, error)

type Decision struct {
    Allow   bool
    Score   int      // the highest signal score
    Signals []Signal // in Engine.Checkers order
}

type Engine struct {
    Checkers  []Checker
    DeclineAt int
}

func (e *Engine) Evaluate(ctx context.Context, req Request) (Decision, error)
```

Rules the tests check:

- `TestMemStoreConcurrentPosts`: 32 writers post 25 entries each while 8
  readers call `Balance` and `History`. Every final balance and the history
  length must be exact, and `-race` must stay quiet. Day 10's allocation
  budgets still hold: a mutex doesn't allocate.
- `Evaluate` runs every checker concurrently. Each test checker waits until
  all of them have started, so a sequential loop can't pass.
- `Decision.Score` is the highest score, and `Allow` is
  `Score < DeclineAt`: a score exactly at the threshold declines. No
  checkers means allow, with score 0.
- `Signals` has one entry per checker, in `Checkers` order, whatever order
  they finish in. If a checker leaves `Signal.Checker` empty, `Evaluate`
  fills it in from `Name()`.
- If any checker fails, `Evaluate` returns an error that wraps it
  (`errors.Is` finds it), and by the Day 1 convention the zero `Decision`.
- `Static` with a `Delay` returns `ctx.Err()` as soon as `ctx` is
  cancelled.

### A race-free ledger {#s3-a-race-free-ledger}

See the race before you fix it:

```sh
go test -race -run ConcurrentPosts ./internal/ledger
```

Read the first report: which goroutines, which line, read or write. Then add
a `sync.RWMutex` to `MemStore`. `Account`, `Balance` and `History` take
`RLock`. `CreateAccount` and `Post` take `Lock`. Each lock is followed by a
`defer` of its unlock. `Post` must hold the write lock across validation
*and* application, or two entries can both pass the check against the same
old balance. The duplicate-ID check belongs under the lock too. Generate the
entry ID **before** locking: it's the slowest step and touches no shared
state.

```sh
go test -race -count=3 ./internal/ledger
```

`-count=3` runs the tests three times, so a lucky interleaving can't hide a
race. Day 19 covers when an `RWMutex` actually beats a plain `Mutex`.

---

## S3 · Finish and explain {#s3-finish-and-explain}

20 minutes.

Finish today's build step until its tests pass. Then answer the question out loud, as you would to a colleague or an interviewer. Take three or four minutes, then open the model answer to compare.

> What is a data race, and how does Go's race detector find one?

??? note "Model answer"
    1. **A data race** is two goroutines touching the same memory at the same time, at least one writing, with nothing ordering them. The result is undefined, as in C++.
    2. **The detector** instruments every memory access at build time (`-race`) and tracks happens-before relations between goroutines, like ThreadSanitizer, which it is built on.
    3. **It only sees races that happen** in the run, so tests must exercise the concurrent paths. Run them more than once with `-count`.
    4. **Cost:** several times slower and more memory, so it runs in tests and CI, not in production.

## Wrap-up

Next: [Day 14 · G, M and P](day-14.md), which carries on from here.
