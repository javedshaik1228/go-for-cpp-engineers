# Day 14 · G, M and P

Today you define the risk checker's types. And you look underneath
goroutines at the scheduler: the G, M and P that replace your thread pools,
and what happens when a goroutine blocks.

| | Session | What you do |
|---|---|---|
| S1 | [Learn](#s1-learn) | G, M and P. Three ways to block. Preemption and sysmon |
| S2 | [Build](#s2-build) | Risk types |
| S3 | [Finish and explain](#s3-finish-and-explain) | Get today's tests green, then answer one question out loud |

**By the end of today** the risk types are defined and green. And you can
draw G, M and P, and say what each one is.

---

## S1 · Learn {#s1-learn}

20 minutes. Read, and run the snippets that look surprising.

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
    use, and since Go 1.25 it follows the container's CPU limit on Linux (Day 41).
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

### Three ways to block

| The goroutine waits on | Its thread (M) | Its P | Who wakes it |
|---|---|---|---|
| A channel, a mutex, `time.Sleep`, `select` | Runs other Gs | Stays with the M | The goroutine on the other side, or a timer |
| A blocking system call: file I/O, most cgo calls | Blocked in the kernel with the G | Handed to another M if the call lingers | The call returning. Then the G needs a P again |
| A network read with no data | Runs other Gs | Stays with the M | The netpoller (epoll, kqueue, IOCP) |

**Parking in user space.** For channels, mutexes and timers, the runtime
takes the G off its M (`gopark`) and records who can wake it. The M then
runs the next G from its P. No system call and no kernel context switch.

**A blocking system call.** Reading a regular file, `fsync`, or calling into
C: the M has to enter the kernel and stays there with its G. On the way in,
the runtime marks the P "in syscall" but leaves it attached, betting that
the call is short. If it is, the M just carries on. If the call lasts,
sysmon (below) takes the P back and gives it to another M, waking an idle
thread or starting a new one. So the other goroutines on that P keep
running. When the call returns, the G needs a P again. The M tries to get
one, and if none is free it puts the G on the global run queue and goes
idle.

So thread count can exceed `GOMAXPROCS`. Eight Ps and 200 goroutines stuck
in slow disk reads means more than 200 threads. The default cap is 10,000
threads (`runtime/debug.SetMaxThreads`). Past it the program crashes.

**A network read with no data.** The runtime puts every socket in
non-blocking mode. When `conn.Read` would block (`EAGAIN`), the G parks on
the **netpoller**. That's the runtime's wrapper around epoll on Linux,
kqueue on macOS and the BSDs, and IOCP on Windows. The M goes back to
running other Gs, and no thread waits on that socket. An M that looks for
work polls the netpoller without blocking. An M with nothing to do may block
in it. Sysmon polls it if nobody has for 10 ms. When data arrives, the G
becomes runnable and goes on a run queue. Then its `Read` retries and
returns the bytes.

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
    downstream's capacity (Day 16), not where the work is just waiting.

!!! info "Internals"
    Regular files aren't pollable on Linux (epoll rejects them), so
    `os.File.Read` on a disk file is a real blocking syscall that ties up an
    M. Pipes and sockets go through the netpoller. A cgo call also holds its
    M for the whole call. That's why a C library that blocks can make a Go
    program's thread count climb.

### Preemption and sysmon

Go preempts goroutines in two ways:

- **Cooperatively, at function prologues.** The stack check from S1 doubles
  as a preemption point. To ask a G to yield, the runtime poisons its stack
  guard, and the next function call drops into the scheduler.
- **Asynchronously, since Go 1.14.** A G that has run for more than 10 ms
  gets a signal (`SIGURG` on Unix) sent to its thread. If the G stopped at
  an instruction that's safe for the GC, the handler switches it out.
  Otherwise the runtime tries again later.

Before 1.14, a loop without function calls, such as summing a huge slice,
never reached a preemption point. It could starve the other goroutines on
its P and hold up every stop-the-world GC phase until it finished.

**sysmon** is a runtime thread that runs without a P, waking every 20 µs to
10 ms (it backs off when there's nothing to do). It does four jobs:

- It takes Ps back from Ms stuck in system calls.
- It preempts Gs that have run for more than 10 ms.
- It polls the network if nobody has for 10 ms.
- It starts a GC if none has run for two minutes.

---

## S2 · Build {#s2-build}

20 minutes.

You synced the tests for this stretch on [Day 13](day-13.md#s2-build). If Day 13 isn't green yet, finish it first.

### Risk types {#s4-risk-types}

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

---

## S3 · Finish and explain {#s3-finish-and-explain}

20 minutes.

Finish today's build step until its tests pass. Then answer the question out loud, as you would to a colleague or an interviewer. Take three or four minutes, then open the model answer to compare.

> What are G, M and P in the Go scheduler, and why is there a P at all?

??? note "Model answer"
    1. **G** is a goroutine, **M** an OS thread, **P** a scheduling context. There are `GOMAXPROCS` Ps and an M needs a P to run Go code.
    2. **Each P has a local run queue**, so most scheduling needs no global lock. Idle Ps steal half of another P's queue.
    3. **P exists so blocked threads don't hold the scheduler:** when an M
       blocks in a syscall, the runtime gives its P to another M. Go code
       keeps running on `GOMAXPROCS` threads.
    4. **Preemption:** since Go 1.14 a long-running goroutine is interrupted asynchronously, so one tight loop can't starve the rest.

## Wrap-up

Next: [Day 15 · Channels and select](day-15.md), which carries on from here.
