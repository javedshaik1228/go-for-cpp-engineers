# Interview prep

Senior Go interviews have a predictable shape. A screen checks fundamentals
fast, often by phone or as an online test. Then come live coding or a
take-home, a system design round, and a detailed discussion of something you
built. Syntax gets five minutes. The senior signal is whether you can do
three things. Say what the runtime does underneath your code. Write
concurrent code that survives `-race` and cancellation. And argue about
failure modes in a distributed design without hand-waving.

For a C++ engineer the gaps are predictable as well. The runtime (scheduler,
GC, escape analysis) now makes decisions that you used to make yourself. Go
interviews spend most of their time on the service layer: context, timeouts,
idempotency, the outbox. The course is ordered to close both, and `payd`
gives you one system you can defend end to end.

## Depth needed

The five pillars these interviews test, how deep each one goes, and where the
course covers it.

| Pillar | Depth | What gets probed | Days |
|---|---|---|---|
| Go language and runtime internals | Medium-high | Slice headers and aliasing, interface layout, escape analysis, GC pacing, scheduler basics | [1](../course/day-01.md), [4](../course/day-04.md), [7](../course/day-07.md), [10](../course/day-10.md), [13](../course/day-13.md) |
| Concurrency and synchronization | Deep | Channels and `select`, `context`, errgroup, leaks, mutexes vs atomics, the memory model, live coding under `-race` | [13](../course/day-13.md), [16](../course/day-16.md), [19](../course/day-19.md) |
| Microservices, RPC and event-driven | Deep | HTTP and gRPC servers, timeouts, retries, circuit breakers, idempotency, outbox, Kafka semantics, graceful shutdown | [22](../course/day-22.md), [25](../course/day-25.md), [32](../course/day-32.md), [35](../course/day-35.md), [38](../course/day-38.md) |
| Databases and caching | Medium-high | Connection pools, isolation levels, row locking, indexes, cache-aside, stampedes | [19](../course/day-19.md), [28](../course/day-28.md), [32](../course/day-32.md) |
| Cloud, Kubernetes and observability | Practical | Container limits, `GOMAXPROCS` and `GOMEMLIMIT`, probes, metrics, tracing, pprof in production | [22](../course/day-22.md), [25](../course/day-25.md), [41](../course/day-41.md) |

"Practical" means you've done it and can explain the knobs. Nobody expects
you to design the Kubernetes scheduler.

## Readiness checklist

Tick an item when you can do it from memory, out loud, in about five
minutes, and answer one follow-up. The day links show where each item is
built and drilled.

### Go internals

- [ ] **Slice internals.** Draw the slice header (pointer, length,
  capacity), say when `append` reallocates and roughly how capacity grows,
  and show how a callee's `append` overwrites a caller's elements. Fix it
  with a full slice expression `s[a:b:c]`, `copy` or `slices.Clone`.
  Day [4](../course/day-04.md).
- [ ] **Interface layout and typed nil.** Explain `iface` (itab plus data
  pointer) vs `eface` (type plus data pointer). Explain how a method call
  dispatches through the itab, and why a nil `*MyError` returned as `error`
  is not `nil`. Day [7](../course/day-07.md).
- [ ] **Escape analysis and GC pacing.** Read `go build -gcflags=-m` output
  and explain why a value escapes. Explain what a heap allocation costs
  compared with the stack, and how `GOGC` and `GOMEMLIMIT` set the GC's pace
  inside a container. Day [10](../course/day-10.md).

### Concurrency

- [ ] **The GMP scheduler.** Walk through G, M and P, local and global run
  queues and work stealing. Contrast a blocking syscall with a network read.
  In a syscall, the runtime hands the P off so other goroutines keep
  running, and sysmon notices long syscalls. In a network read, the
  goroutine parks on the netpoller and the thread keeps working. Explain
  cooperative and asynchronous preemption. Day [13](../course/day-13.md).
- [ ] **A bounded worker pool that can't leak.** `errgroup.WithContext` with
  `SetLimit`, the first error cancels the rest, and no goroutine stays
  blocked after an early failure or a timeout. Prove it with goleak.
  Day [16](../course/day-16.md).
- [ ] **Live-code concurrency under `go test -race`.** A thread-safe LRU
  cache with TTLs, a token-bucket rate limiter, and a singleflight loader,
  each with a test that hammers it from many goroutines.
  Days [19](../course/day-19.md), [22](../course/day-22.md).

### Microservices and RPC

- [ ] **Graceful shutdown.** `signal.NotifyContext`, flip readiness, wait
  for the load balancer, `http.Server.Shutdown` with a deadline, gRPC
  `GracefulStop` with a `Stop` fallback, then drain background workers in
  dependency order. Day [38](../course/day-38.md).
- [ ] **The 5-minute scatter-gather walkthrough.** Bounded fan-out under a
  deadline, hedging only for idempotent reads, a circuit breaker on atomics,
  and the numbers you measured (ghz is optional). Days
  [16](../course/day-16.md), [25](../course/day-25.md), plus the
  [walkthrough script](walkthrough.md).
- [ ] **Kafka consumer groups, idempotency and the outbox.** Partition keys
  and per-key ordering, rebalancing, offset commits and at-least-once
  delivery, idempotent consumers, dead-letter queues, and why the outbox
  beats "publish after commit". Days [32](../course/day-32.md),
  [35](../course/day-35.md).

### Data and cloud

- [ ] **Connection pools and context-aware queries.** `SetMaxOpenConns`,
  `SetMaxIdleConns`, `SetConnMaxLifetime` and `SetConnMaxIdleTime` on
  `database/sql`, the pgxpool equivalents, `QueryContext` everywhere, and
  what pool exhaustion looks like in metrics. Day [28](../course/day-28.md).
- [ ] **Capture and read pprof profiles.** `net/http/pprof` on an admin
  listener, `go tool pprof -http`, CPU, heap and goroutine profiles, and
  `-base` to diff two heap profiles. Days [10](../course/day-10.md),
  [41](../course/day-41.md).
- [ ] **Kubernetes container tuning.** `GOMAXPROCS` follows the cgroup CPU
  limit since Go 1.25 (so `automaxprocs` is legacy), `GOMEMLIMIT` is still
  yours to set, readiness vs liveness probes, and OpenTelemetry traces across
  services. Days [25](../course/day-25.md), [41](../course/day-41.md).

## How to use this section

Each day ends with a question to answer out loud in S3, and the day that
finishes a milestone ends with a full interview drill. Around them:

- [Target companies](companies.md): what's public about each company on your
  list, and which days and drills to prioritize for each.
- [Take-home playbook](take-home.md): how to scope, structure and submit a
  coding test, using `payd` as the model.
- [Quick-fire fundamentals](rapid-fire.md): about 50 short questions for
  phone screens and online tests. Run through them the night before.
- [Extra drills](extra-drills.md): seven design drills mapped to the
  companies, with model answers.
- [5-minute walkthrough](walkthrough.md): a minute-by-minute script for
  presenting `payd`, with the diagram and the questions that follow.
