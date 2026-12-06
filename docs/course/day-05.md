# Day 5 · Goroutines and the scheduler

Today `payd` stops being single-threaded. The ledger's `MemStore` gets the
lock it has been missing, proven by a test that fails under `-race` without
it, and a new `risk` package asks several fraud checkers at once and
combines their answers. Underneath sits the part of the runtime that
replaces your thread pools and event loops: the scheduler.

| | Session | What you do |
|---|---|---|
| S1 | [Concepts](#s1-concepts) | Goroutines vs threads and coroutines, G, M and P, growable stacks, channels and `select` |
| S2 | [Internals and gotchas](#s2-internals-and-gotchas) | Syscalls vs the netpoller, preemption and sysmon, channel traps, the race detector |
| S3 | [Build: a race-free ledger](#s3-a-race-free-ledger) | `sync.RWMutex` in `MemStore`, proven with `-race` |
| S4 | [Build: risk types](#s4-risk-types) | `Request`, `Signal`, `Checker`, `Func`, `Static` |
| S5 | [Build: fan-out](#s5-fan-out) | `Engine.Evaluate`: one goroutine per checker, results in order |
| S6 | [Drill](#s6-drill) | Blocking syscall vs network read, out loud |

**By the end of today** `go test -race ./...` is green while 40 goroutines
hammer the ledger, the risk engine runs every checker at the same time, and
you can draw G, M and P on a whiteboard and say what happens when a
goroutine blocks.

| C++ you know | Go you'll use today |
|---|---|
| `std::thread`, `std::async`, `std::future` | `go f()`: a goroutine, with no handle |
| C++20 coroutines (stackless, `co_await`) | Goroutines with growable stacks, which can block anywhere |
| A thread pool with a work queue | The runtime scheduler (G, M, P) |
| An epoll or Boost.Asio event loop | Blocking-style code on the netpoller |
| `std::latch`, `thread::join` | `sync.WaitGroup`, `wg.Go` |
| A mutex, a condition variable and a `std::deque` | Channels and `select` |
| `std::shared_mutex` | `sync.RWMutex` (Day 7 goes deeper) |
| ThreadSanitizer (`-fsanitize=thread`) | `go test -race` |

---

## S1 · Concepts {#s1-concepts}

20 minutes. Read, and run the snippets that look surprising.

### A goroutine is a call that runs on its own

`go f(x)` evaluates `f` and `x` right away, starts the call concurrently and
returns at once. There's no handle: you can't join a goroutine, cancel it,
read its return value or ask whether it's still running. Everything
`std::thread` and `std::future` gave you becomes an explicit choice:

- results come back on a channel, or into memory you synchronize;
- completion is a `sync.WaitGroup` (or errgroup, Day 6);
- cancellation is a `context.Context` the goroutine checks (Day 6);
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

A goroutine starts with a 2 KiB stack (the runtime minimum; it may start new
goroutines at the average size it has observed). Every function prologue
compares the stack pointer with a guard. When the next frame doesn't fit,
`runtime.morestack` allocates a new contiguous stack, typically twice the
size, copies the old one over and fixes up the pointers into it. The GC
shrinks stacks that are mostly unused. The limit is 1 GB on 64-bit
platforms.

Copying works because the runtime knows where every pointer into a stack
lives, and escape analysis (Day 4) keeps heap objects from pointing into
one. The result: a parked goroutine costs a few kilobytes, and a hundred
thousand of them is routine.

### G, M and P

<div class="illo" data-illo="gmp"></div>

The scheduler runs many goroutines (G) on a few OS threads (M). A thread runs
Go code only while it holds a P, a scheduling context with its own queue of
runnable goroutines. `GOMAXPROCS` is the number of Ps.

??? info "What's happening"
    The scheduler multiplexes many Gs onto a few Ms through Ps:

    - **G** is a goroutine: a stack, saved registers and a status.
    - **M** ("machine") is an OS thread. It runs Go code only while it holds a P.
    - **P** ("processor") is a scheduling context. Each P owns a local run
      queue of up to 256 runnable Gs, a `runnext` slot for the G it should run
      next, and per-P caches such as the allocator's `mcache`, so most
      scheduling and small allocations take no global lock.

    `GOMAXPROCS` is the number of Ps, so it caps how many goroutines execute Go
    code at the same instant. It defaults to the number of CPUs the process may
    use, and since Go 1.25 it follows the container's CPU limit on Linux (Day 14).
    It does **not** cap threads: an M stuck in a long system call hands its P to
    another M (S2).

    ```mermaid
    flowchart LR
      GRQ[("global run queue")]
      subgraph P0["P0"]
        RN0["runnext"] --- LRQ0[("local run queue, up to 256 Gs")]
      end
      subgraph P1["P1"]
        RN1["runnext"] --- LRQ1[("local run queue")]
      end
      M0["M0: OS thread"] -->|"runs Gs from"| P0
      M1["M1: OS thread"] -->|"runs Gs from"| P1
      M2["M2: in a syscall, no P"]
      P1 -.->|"idle: steals half"| LRQ0
      GRQ -.->|"checked periodically"| P0
    ```

    When an M needs its next G, `findRunnable` in `runtime/proc.go` looks, in
    order, at:

    1. `runnext`, then the local queue. A G created by `go` or woken by a
       channel operation usually goes into `runnext`, so it runs next on the same
       P with warm caches.
    2. The global queue. Every 61st scheduling tick it's checked first, so it
       can't starve.
    3. The netpoller, for goroutines whose network I/O is ready (S2).
    4. Other Ps: an idle P picks victims at random and steals half of a local
       queue. This is **work stealing**.

    When a local queue overflows, half of it moves to the global queue. When
    there's nothing to run anywhere, the M spins briefly and then sleeps.

### Channels

<div class="illo" data-illo="chan"></div>

A channel is a conveyor with a fixed number of slots and two waiting lines.
A send blocks when the belt is full, a receive when it is empty, and an
unbuffered channel has no belt at all: sender and receiver meet.

??? info "What's happening"
    A channel is a typed, synchronized FIFO. In `runtime/chan.go` it's a ring
    buffer, a lock and two queues of waiting goroutines, senders and receivers.

    ```go
    jobs := make(chan Job, 64)  // buffered: a send blocks only when 64 are queued
    done := make(chan struct{}) // unbuffered: a send waits for a receiver

    jobs <- j                   // send
    j, ok := <-jobs             // receive; ok is false once jobs is closed and drained
    for j := range jobs { ... } // receive until closed
    close(jobs)                 // "no more values", seen by every receiver

    func produce(out chan<- Job) // send-only parameter; <-chan Job is receive-only
    ```

    An unbuffered channel is a rendezvous: the send completes only when a
    receiver takes the value, and the runtime copies it straight from one
    goroutine's stack to the other's. A buffered channel decouples the two by
    up to its capacity. Either way, a send happens before the matching receive
    completes, so data handed over a channel needs no other synchronization.

    === "C++"

        ```cpp
        template <class T> class BoundedQueue {
            std::mutex mu_;
            std::condition_variable not_full_, not_empty_;
            std::deque<T> q_;
            std::size_t cap_;
            bool closed_ = false;
          public:
            void push(T v) {
                std::unique_lock lk(mu_);
                not_full_.wait(lk, [&] { return q_.size() < cap_; });
                q_.push_back(std::move(v));
                not_empty_.notify_one();
            }
            // pop(), close(), and timed variants of each...
        };
        ```

    === "Go"

        ```go
        q := make(chan T, capacity) // push: q <- v   pop: v, ok := <-q   close: close(q)
        ```

### select

`select` waits on several channel operations and runs exactly one of them:

```go
select {
case r := <-results:
    use(r)
case out <- next:
    advance()
case <-ctx.Done(): // cancellation, Day 6
    return ctx.Err()
default: // runs only if no case is ready right now: a non-blocking select
}
```

If several cases are ready, `select` picks one uniformly at random. Case
order is not a priority. A case on a nil channel is never ready, which is
how you switch a case off inside a loop (`in = nil` once the input is
exhausted). An empty `select {}` blocks forever.

### Two recent changes that remove classic bugs

- **`wg.Go(f)`** (Go 1.25) does `Add(1)`, starts `f` and defers `Done`. The
  old bug, calling `Add` inside the goroutine so `Wait` can return before it
  runs, can't be written any more.
- **Per-iteration loop variables** (Go 1.22, with `go 1.22` or later in
  `go.mod`). Each iteration gets its own `i` and `c`, so the closures above
  capture that iteration's values. Older code has `i, c := i, c` lines to
  work around the single shared variable.

!!! example "Try it: merge with select, fan out with wg.Go"
    A nil channel switches off a finished `select` case, and `wg.Go` with
    per-iteration variables needs no locks. Press **Run**, or **Edit** to
    change it first.

    ```go title="examples/tryit/day05-select/main.go"
    --8<-- "examples/tryit/day05-select/main.go"
    ```

---

## S2 · Internals and gotchas {#s2-internals-and-gotchas}

20 minutes.

### Three ways to block

| The goroutine waits on | Its thread (M) | Its P | Who wakes it |
|---|---|---|---|
| A channel, a mutex, `time.Sleep`, `select` | Runs other Gs | Stays with the M | The goroutine on the other side, or a timer |
| A blocking system call: file I/O, most cgo calls | Blocked in the kernel with the G | Handed to another M if the call lingers | The call returning; then the G needs a P again |
| A network read with no data | Runs other Gs | Stays with the M | The netpoller (epoll, kqueue, IOCP) |

**Parking in user space.** For channels, mutexes and timers the runtime
takes the G off its M (`gopark`), records who can wake it, and the M runs
the next G from its P. No system call and no kernel context switch.

**A blocking system call.** Reading a regular file, `fsync`, or calling
into C: the M has to enter the kernel and stays there with its G. On the
way in, the runtime marks the P "in syscall" but leaves it attached, betting
that the call is short; if it is, the M just carries on. If the call
lingers, sysmon (below) retakes the P and hands it to another M, waking an
idle thread or starting a new one, so the other goroutines on that P keep
running. When the call returns, the G needs a P again. The M tries to get
one, and if none is free it puts the G on the global run queue and goes
idle.

So thread count can exceed `GOMAXPROCS`. Eight Ps and 200 goroutines stuck
in slow disk reads means more than 200 threads. The default cap is 10,000
threads (`runtime/debug.SetMaxThreads`); past it the program crashes.

**A network read with no data.** The runtime puts every socket in
non-blocking mode. When `conn.Read` would block (`EAGAIN`), the G parks on
the **netpoller**, the runtime's wrapper around epoll on Linux, kqueue on
macOS and the BSDs, and IOCP on Windows. The M goes back to running other
Gs, and no thread waits on that socket. An M looking for work polls the
netpoller without blocking, an M with nothing at all to do may block in it,
and sysmon polls it if nobody has for 10 ms. When data arrives, the G
becomes runnable, lands on a run queue, and its `Read` retries and returns
the bytes.

=== "C++"

    ```cpp
    // Boost.Asio with C++20 coroutines: efficient, but async all the way down.
    asio::awaitable<void> session(tcp::socket s) {
        char buf[4096];
        for (;;) {
            std::size_t n = co_await s.async_read_some(asio::buffer(buf), asio::use_awaitable);
            co_await asio::async_write(s, asio::buffer(buf, n), asio::use_awaitable);
        }
    }
    ```

=== "Go"

    ```go
    // Straight-line blocking code; the runtime runs the epoll loop for you.
    func session(c net.Conn) {
        defer c.Close()
        buf := make([]byte, 4096)
        for {
            n, err := c.Read(buf) // parks this goroutine on the netpoller, not the thread
            if err != nil {
                return
            }
            if _, err := c.Write(buf[:n]); err != nil {
                return
            }
        }
    }
    // for { c, err := ln.Accept(); ...; go session(c) }
    ```

!!! warning "C++ instinct"
    Don't build an event loop, or a goroutine pool, to save threads on I/O.
    One goroutine per connection, written as blocking code, is the idiom, and
    100,000 idle connections are 100,000 parked goroutines with no threads
    behind them. Bound concurrency where it costs something, such as CPU or a
    downstream's capacity (Day 6), not where the work is just waiting.

!!! info "Internals"
    Regular files aren't pollable on Linux (epoll rejects them), so
    `os.File.Read` on a disk file is a real blocking syscall that ties up an
    M. Pipes and sockets go through the netpoller. A cgo call also holds its
    M for the whole call, which is why a C library that blocks can make a Go
    program's thread count climb.

### Preemption and sysmon

Go preempts goroutines in two ways:

- **Cooperatively, at function prologues.** The stack check from S1 doubles
  as a preemption point. To ask a G to yield, the runtime poisons its stack
  guard, and the next function call drops into the scheduler.
- **Asynchronously, since Go 1.14.** A G that has run for more than 10 ms
  gets a signal (`SIGURG` on Unix) sent to its thread. If the G stopped at
  an instruction that's safe for the GC, the handler switches it out;
  otherwise the runtime tries again later.

Before 1.14, a loop without function calls, such as summing a huge slice,
never reached a preemption point. It could starve the other goroutines on
its P and hold up every stop-the-world GC phase until it finished.

**sysmon** is a runtime thread that runs without a P, waking every 20 µs to
10 ms (it backs off when there's nothing to do). It retakes Ps from Ms stuck
in system calls, preempts Gs that have run for more than 10 ms, polls the
network if nobody has for 10 ms, and starts a GC if none has run for two
minutes.

### Channel gotchas

| Operation | nil channel | Open channel | Closed channel |
|---|---|---|---|
| Send | Blocks forever | Blocks until there's room or a receiver | **Panics** |
| Receive | Blocks forever | Blocks until a value arrives | Drains the buffer, then returns the zero value with `ok == false` |
| `close` | **Panics** | Succeeds | **Panics** |

- Only the sender closes, because only the sender knows it's done. With
  several senders, close after all of them have finished: a goroutine that
  runs `wg.Wait()` and then `close(ch)`. That's the closer goroutine in
  today's `Evaluate`.
- You never need to close a channel to free it: unreachable channels are
  collected like anything else. Close only to tell receivers "no more".
- A buffer doesn't fix a deadlock. It postpones it until the buffer fills.

!!! warning "C++ instinct"
    A blocked goroutine is never collected, and neither is anything its stack
    references. `Evaluate` starts one sender per checker. With an unbuffered
    results channel, any early return from the reading loop would strand
    every remaining sender on `results <-` forever: a goroutine leak. A
    buffer of `len(Checkers)` gives every sender a slot, so it can always
    deliver and exit. Today's `Evaluate` reads everything, so the buffer is
    insurance; Day 6's returns at a deadline and depends on it.

!!! example "Try it: closed and nil channels"
    What receive, range and send do on a closed channel. The commented
    lines show the runtime's deadlock detector. Press **Run**, or **Edit**
    to change it first.

    ```go title="examples/tryit/day05-channels/main.go"
    --8<-- "examples/tryit/day05-channels/main.go"
    ```

### Testing concurrent code

- **`t.Fatal` only on the test's goroutine.** `t.Fatal` and `t.FailNow` call
  `runtime.Goexit`, which ends only the goroutine they run in. From
  goroutines you start, call `t.Error` and return. `go vet`'s
  `testinggoroutine` check reports the mistake.
- **No sleeps as synchronization.** `TestEvaluateRunsChecksConcurrently`
  proves concurrency with a barrier: each checker blocks until all of them
  have started, so a sequential `Evaluate` can never finish. Its 5-second
  context is a safety net, not a timing assertion.

### The race detector

`-race` rebuilds your code with every memory access instrumented and links
ThreadSanitizer's runtime, the same engine as Clang's
`-fsanitize=thread`. It tracks happens-before with vector clocks and
reports two accesses to one location, at least one a write, with no
ordering between them. It finds races only on paths that actually run, so
it's only as good as your tests' concurrency. The Go docs put the cost at
5–10x memory and 2–20x execution time for a typical program: run it in tests
and CI, not in production builds.

Without the mutex, today's ledger test produces reports like this one
(trimmed; your paths and line numbers will differ):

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

### Watching the scheduler

- `GODEBUG=schedtrace=1000 ./yourprogram` prints a line per second:
  `gomaxprocs`, idle Ps, threads, spinning threads, the global queue length
  and every P's local queue length.
- `go test -trace trace.out` (or `runtime/trace` in a program) records an
  execution trace, and `go tool trace trace.out` shows every goroutine on
  every P over time. Since Go 1.21 tracing costs about 1–2% CPU for many
  programs, down from 10–20%.

---

## S3–S5 · Build {#s3-s5-build}

About 60 minutes: one session per step below.

### Start

```sh
cd ~/code/payd
"$COURSE/scripts/sync-tests.sh" 05 .
go test -race ./internal/ledger   # TestMemStoreConcurrentPosts fails: a data race
go test ./...                     # internal/risk doesn't build yet: no package code
```

If Day 4 isn't finished, `"$COURSE/scripts/checkpoint.sh" 04 .` replaces your
code with the Day 4 solution so you start from green. Commit first: it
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
  length must be exact, and `-race` must stay quiet. Day 4's allocation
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

### S3 · A race-free ledger {#s3-a-race-free-ledger}

See the race before you fix it:

```sh
go test -race -run ConcurrentPosts ./internal/ledger
```

Read the first report: which goroutines, which line, read or write. Then add
a `sync.RWMutex` to `MemStore`. `Account`, `Balance` and `History` take
`RLock`; `CreateAccount` and `Post` take `Lock`; each lock is followed by a
`defer` of its unlock. `Post` must hold the write lock across validation
*and* application, or two entries can both validate against the same old
balance. The duplicate-ID check belongs under the lock too. Generate the
entry ID **before** locking: it's the slowest step and touches no shared
state.

```sh
go test -race -count=3 ./internal/ledger
```

`-count=3` runs the tests three times, so a lucky interleaving can't hide a
race. Day 7 covers when an `RWMutex` actually beats a plain `Mutex`.

### S4 · Risk types {#s4-risk-types}

Write `internal/risk/risk.go`: the package comment, `Request`, `Signal`,
`Checker`, `Func` and `Static`. `Func` returns an unexported struct that
holds the name and the function, because a bare function type, the
`http.HandlerFunc` trick, has nowhere to keep the name. `Static.Check` waits
with `time.NewTimer` and a `select` on `ctx.Done()`, and stops the timer on
the way out.

The test file also needs `Engine`, so stub it to compile: `Decision`,
`Engine`, and an `Evaluate` that returns `Decision{}, nil`. Then:

```sh
go test -run Static ./internal/risk
```

### S5 · Fan-out {#s5-fan-out}

Write `internal/risk/engine.go`. Start one goroutine per checker with
`wg.Go`. Each one sends an indexed result on a channel buffered to
`len(e.Checkers)`. A closer goroutine waits for the group and closes the
channel, and a `range` loop puts each signal at its index, tracks the highest
score, and collects errors wrapped with the checker's name. Then the full
suite:

```sh
go test -race ./...
golangci-lint run
```

Optionally, watch the checkers run in parallel:

```sh
go test -run Concurrently -trace trace.out ./internal/risk
go tool trace trace.out   # opens a browser: find the checker goroutines spread over several Ps
rm trace.out
```

**Stretch.** Write a second `Evaluate` that drops the channel: a
`[]Signal` and a `[]error` indexed by checker, filled by `wg.Go` goroutines,
read after `wg.Wait()`. It's shorter. Then argue which is clearer, and which
one still works once tomorrow's version has to stop at a deadline without
waiting for slow checkers. There are no course tests for it: run today's
tests against it.

??? example "Today's tests"

    === "concurrency_test.go"

        ```go
        --8<-- "solutions/day05/internal/ledger/concurrency_test.go"
        ```

    === "engine_test.go"

        ```go
        --8<-- "solutions/day05/internal/risk/engine_test.go"
        ```

??? tip "Hint 1: the results channel"
    Buffer it to the number of senders: `make(chan result, len(e.Checkers))`.
    Then every goroutine can deliver its result and exit, whether or not
    anyone is reading at that moment.

??? tip "Hint 2: getting checker order back"
    Send the index along with the answer,
    `type result struct { i int; sig Signal; err error }`, pre-size the output
    with `make([]Signal, len(e.Checkers))`, and write `d.Signals[r.i]`. The
    loop variables `i` and `c` are per iteration, so each closure sees its
    own.

??? tip "Hint 3: knowing when to stop reading"
    Close the channel once every sender is done, from one place that knows:
    `go func() { wg.Wait(); close(results) }()`. Then `for r := range results`
    ends by itself. Receiving exactly `len(e.Checkers)` times works too, and
    needs no close.

??? tip "Hint 4: score and errors"
    `d.Score = max(d.Score, r.sig.Score)` uses the `max` built-in (Go 1.21).
    Wrap each failure as `fmt.Errorf("risk: %s: %w", name, err)`, collect
    them in a slice, and return `errors.Join(errs...)` if it isn't empty.
    Set `d.Allow = d.Score < e.DeclineAt` last.

??? success "Reference solution"

    === "memstore.go"

        ```go
        --8<-- "solutions/day05/internal/ledger/memstore.go"
        ```

    === "risk.go"

        ```go
        --8<-- "solutions/day05/internal/risk/risk.go"
        ```

    === "engine.go"

        ```go
        --8<-- "solutions/day05/internal/risk/engine.go"
        ```

Commit when it's green:

```sh
git add -A && git commit -m "Day 5: race-free ledger, risk fan-out"
```

---

## S6 · Drill {#s6-drill}

20 minutes. Set the timer, answer out loud as if to an interviewer (aim
for 3–4 minutes), then open the model answer and compare.

> What does the Go scheduler do when a goroutine makes a blocking system
> call, and what does it do when a goroutine reads from a network socket
> that has no data?

??? note "Model answer"
    **What's being tested.** Whether you know the runtime under goroutines
    well enough to predict thread counts and latency, and whether you can
    tell the two kinds of blocking apart.

    **Senior-level outline.**

    1. **GMP in one breath.** Gs are goroutines, Ms are OS threads, Ps are
       scheduling contexts with local run queues; there are `GOMAXPROCS` Ps,
       and an M needs a P to run Go code. Idle Ps check the global queue and
       the netpoller, then steal half of another P's queue.
    2. **Blocking syscall.** The M enters the kernel with its G. The P is
       marked "in syscall"; if the call lingers, sysmon retakes the P and
       hands it to another M (an idle one or a new thread), so other
       goroutines keep running. When the call returns, the G needs a P
       again: the M reacquires one or parks the G on the global queue.
       Thread count can therefore grow past `GOMAXPROCS`, which limits
       threads running Go code, not threads.
    3. **Network read with no data.** Sockets are non-blocking. The read
       gets `EAGAIN`, the G parks on the netpoller (epoll, kqueue, IOCP) and
       the M runs other Gs. No thread is blocked. When the socket becomes
       readable, a scheduler poll (or sysmon's) makes the G runnable, it
       lands on a run queue, and the read retries.
    4. **Consequences.** Network concurrency is cheap: 100,000 idle
       connections are 100,000 parked goroutines of a few KB each. File I/O
       and cgo calls are where threads come from, so a storm of slow disk
       reads or blocking C calls shows up as thread growth.
    5. **Preemption and sysmon.** sysmon runs without a P, retakes Ps from
       long syscalls, polls the network, and preempts goroutines running
       more than 10 ms; since Go 1.14 that preemption is signal-based, so a
       tight loop can't hold a P forever.

    **Follow-ups to expect.**

    - *"What's work stealing?"* An idle P takes half of a random victim's
      local queue, after checking its own queue, the global queue and the
      netpoller.
    - *"What does `GOMAXPROCS` control?"* The number of Ps: how many
      goroutines execute Go code at once. Not the thread count. Since Go
      1.25 it follows the cgroup CPU limit on Linux (Day 14).
    - *"Why could a tight loop starve the scheduler before Go 1.14?"*
      Preemption only happened at function prologues, and a loop without
      calls never reached one. It also stalled stop-the-world GC phases.
    - *"How many threads does a Go program use?"* Up to `GOMAXPROCS`
      running Go code, plus sysmon, plus any blocked in syscalls or cgo, plus
      idle ones the runtime keeps for reuse. The default cap is 10,000.

    **C++ comparison worth saying.** Thread-per-connection C++ pays a thread
    and its stack per connection. Boost.Asio's `io_context` gets epoll-level
    efficiency but makes you write callbacks or `co_await` all the way down.
    Go gives you Asio-like efficiency with blocking-style code, because the
    runtime runs the event loop and the context switches. The price is that
    you don't control the scheduler, and blocking syscalls still cost
    threads.

    **Where it comes up.** It's the GMP scheduler item on the
    [interview checklist](../interview/index.md), and a standard question at
    backends that hold many connections at once, such as JioHotstar's
    live-event traffic or Infostellar's ground-station links (see
    [target companies](../interview/companies.md)).

---

## Wrap-up

**Interview checklist items covered today:** the GMP scheduler, and the
start of live-coding concurrency under `go test -race` (Day 7 finishes
it). See the [interview checklist](../interview/index.md).

**Further reading** (all free and official):

- [Effective Go: concurrency](https://go.dev/doc/effective_go#concurrency)
- [The Go memory model](https://go.dev/ref/mem), for what a channel
  operation or a `WaitGroup` guarantees
- [Data race detector](https://go.dev/doc/articles/race_detector), including
  its cost and the races it can't see
- [More powerful Go execution traces](https://go.dev/blog/execution-traces-2024)
- [`runtime/proc.go` at go1.26.11](https://github.com/golang/go/blob/go1.26.11/src/runtime/proc.go):
  the scheduler, `findRunnable` and sysmon, with long comments worth reading
- [`runtime/chan.go` at go1.26.11](https://github.com/golang/go/blob/go1.26.11/src/runtime/chan.go):
  channels in under 1,000 lines
- [Container-aware GOMAXPROCS](https://go.dev/blog/container-aware-gomaxprocs)

**New rows for the [C++ → Go reference](../reference/index.md):**
`std::thread` and `std::async` → goroutines; C++20 coroutines → goroutines
with growable stacks; epoll and Boost.Asio → the netpoller with
blocking-style goroutines; TSan → `-race`; `std::latch` and thread join →
`sync.WaitGroup`.
