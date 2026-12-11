# Course overview

One hour a day, at your own pace: three 20-minute sessions, learn, build,
then finish and explain. Every day ends with its own tests green and one
question answered out loud. Every two to four days a milestone of `payd` is
finished, and its tested snapshot is a checkpoint you can catch up from.

## Part 1 · The language

Modules, values and errors. Slices, maps and iterators. Interfaces and generics.

| Day | Topic | You learn | You build |
|---|---|---|---|
| [**1**](day-01.md) | Packages, zero values and errors | Packages replace headers and translation units. Every type has a zero value. Errors are values. The tools you'll run all course | Currencies and errors |
| [**2**](day-02.md) | Methods and integers that wrap | Methods, and value vs pointer receivers. The toolchain pin. Signed overflow is defined, and wraps | Amounts |
| [**3**](day-03.md) | Matching errors and fuzzing | Matching errors | Parsing and fuzzing (milestone) |
| [**4**](day-04.md) | Slices and append | A slice is a span that can grow. `append` and growth. Aliasing through spare capacity. `range` copies the element | Accounts |
| [**5**](day-05.md) | Maps and strings | Maps. Strings. Map traps. Strings: bytes, runes and copies | Posting |
| [**6**](day-06.md) | Iterators and benchmarks | Iterators: range over functions. Typed constants and `iota`. Benchmarks with `b.Loop` | History and benchmarks (milestone) |
| [**7**](day-07.md) | Interfaces | Interfaces are satisfied implicitly. Interface values are two words. Method sets: `T` vs `*T`. Compile-time interface checks | The Store interface |
| [**8**](day-08.md) | Typed nil and embedding | Embedding is composition, not inheritance. `String` methods, type assertions and type switches. Typed nil: a nil pointer is not a nil interface. Nil receivers, and copies inside interfaces. … | Payment statuses |
| [**9**](day-09.md) | Generics | Generics: type parameters and constraints. Generics aren't templates. Pointer or value receivers: pick one per type | The payment entity (milestone) |

## Part 2 · Runtime and concurrency

Memory and the garbage collector, goroutines and the scheduler, context, and locks.

| Day | Topic | You learn | You build |
|---|---|---|---|
| [**10**](day-10.md) | Stack or heap | Stack or heap: the compiler decides. Benchmark hygiene. Pinning allocations in a test | Baseline |
| [**11**](day-11.md) | The garbage collector | The garbage collector. `GOGC` and `GOMEMLIMIT`. The pacer and mark assists. `sync.Pool`. … | Cut allocations |
| [**12**](day-12.md) | defer, panic and profiling | `defer`. `panic` and `recover`. Weak pointers and cleanups. Memory that doesn't come back | Compare and profile (milestone) |
| [**13**](day-13.md) | Goroutines | A goroutine is a call that runs on its own. Cheaper than threads, more general than coroutines. Growable stacks. The race detector | A race-free ledger |
| [**14**](day-14.md) | G, M and P | G, M and P. Three ways to block. Preemption and sysmon | Risk types |
| [**15**](day-15.md) | Channels and select | Channels. Select. Two recent changes that remove classic bugs. Channel gotchas. … | Fan-out (milestone) |
| [**16**](day-16.md) | Context and deadlines | Context is a cancellation tree. Every blocking step needs a way out. Timers since Go 1.23. Fail open or fail closed | Deadlines and policy |
| [**17**](day-17.md) | errgroup and hedging | errgroup. Three shapes of concurrent work. Why the engine uses errgroup only as a limiter. Hedged requests | Bounded concurrency and hedging |
| [**18**](day-18.md) | Leaks and worker pools | Goroutine leaks. Finding leaks. testing/synctest. Shutting down a pool without "send on closed channel" | A worker pool (milestone) |
| [**19**](day-19.md) | Mutexes and atomics | sync.Mutex does less than std::mutex. RWMutex. Once, OnceFunc and OnceValue. sync/atomic has one memory order. … | An LRU with TTL |
| [**20**](day-20.md) | singleflight and sharding | The Go memory model. singleflight. Stampedes, and why the load is detached. Lock granularity and sharding. … | singleflight and shards |
| [**21**](day-21.md) | Locks in practice | Never call user code under your lock. The race the detector caught. Comparing secrets | The merchant directory (milestone) |

## Part 3 · Services

An HTTP API, gRPC to simulated banks, retries, circuit breakers and tracing.

| Day | Topic | You learn | You build |
|---|---|---|---|
| [**22**](day-22.md) | TCP, io and the HTTP server | TCP and deadlines. io.Reader and io.Writer compose. The net/http server. Server timeouts: zero means forever | The payment service |
| [**23**](day-23.md) | Routing and middleware | Routing with Go 1.22 patterns. Middleware is a function. The rate limiter that drifted. API keys and merchant isolation. … | Rate limiter and middleware |
| [**24**](day-24.md) | JSON, clients and metrics | JSON hardening. Logs and metrics. The route label, and why r.Pattern is empty. The client side: one Client, one pool. … | Routes, JSON and cmd/payd (milestone) |
| [**25**](day-25.md) | gRPC and circuit breakers | Protobuf and buf. gRPC clients, servers and embedding. Deadlines and status codes. Circuit breakers. … | Circuit breaker and error vocabulary |
| [**26**](day-26.md) | Retries and interceptors | Interceptors. Retries, backoff and full jitter. Why Authorize is never hedged. Copying outgoing gRPC metadata | Acquirer client and router |
| [**27**](day-27.md) | Tracing and testing gRPC | OpenTelemetry in Go. Testing gRPC without ports, and shutting servers down | gRPC risk checker, tracing and simulators (milestone) |

## Part 4 · Data

Postgres with row locks and retries, idempotency keys, Redis, and the outbox.

| Day | Topic | You learn | You build |
|---|---|---|---|
| [**28**](day-28.md) | Postgres in your workspace | pgx, pgxpool and database/sql. Transactions. Pool sizing and server-side timeouts. Unclosed rows leak connections | Set up |
| [**29**](day-29.md) | Isolation and optimistic locking | Isolation levels. Optimistic or pessimistic. The lost update. A contract written as tests | Overdrafts, versions and payouts in memory |
| [**30**](day-30.md) | Row locks and migrations | Row locks: SELECT ... FOR UPDATE. Lock order, and the collation trap. Composite indexes. Migrations embedded in the binary. … | Migrations and the Postgres ledger |
| [**31**](day-31.md) | Retries under SERIALIZABLE | One error aborts the transaction. Retries under SERIALIZABLE. Fewer round trips while holding locks. The gap left for Day 12 | Payments, retries and wiring payd (milestone) |
| [**32**](day-32.md) | Idempotency keys | Why bank-side keys aren't enough. Fingerprinting and status codes. Don't store 5xx responses. Stale locks after a process crash | Idempotency store and migration |
| [**33**](day-33.md) | Recovery points | Recovery points (Brandur Leach's pattern). Pinning the bank before the RPC leaves. The subtle trap when ErrAcquirerUnavailable returns. Why MemStore and PGStore clear acquirer on PointCreated | Recovery points and HTTP replay |
| [**34**](day-34.md) | Redis cache-aside | Redis as L2 cache-aside with TTL jitter. Redis is a cache, never the source of truth. Isolating Redis tests without separate instances | Redis merchant cache (milestone) |
| [**35**](day-35.md) | Dual writes and the outbox | The dual-write problem. The transactional outbox. Closing the Day 10 gap: order inside the transaction. Why `querier` lets stores work both standalone and inside `Transactor`. … | Outbox, webhooks schema, and shared tx |
| [**36**](day-36.md) | Relays and partitioned brokers | Partial indexes and `FOR UPDATE SKIP LOCKED`. Never wake the relay before `COMMIT`. `testing/synctest` for `AckTimeout` without waiting 30s | Partitioned broker and relay |
| [**37**](day-37.md) | Idempotent consumers | Partitioned broker, consumer groups, and idempotent consumers | Idempotent webhook enqueuer and Postgres verification (milestone) |

## Part 5 · Running in production

Signed webhooks, ordered shutdown, containers, and incident labs.

| Day | Topic | You learn | You build |
|---|---|---|---|
| [**38**](day-38.md) | Leases and signed webhooks | Why leases beat holding a transaction open over HTTP. HMAC signatures and replay protection | Leases, HMAC signing, and dispatcher |
| [**39**](day-39.md) | Bulkheads, backoff and dead letters | Per-merchant bulkhead and head-of-line blocking. Exponential backoff with full jitter, then DLQ. Gotcha while writing the tests: `httptest.Server.Close` waits for hung handlers | `sim webhook-sink` and smoke test |
| [**40**](day-40.md) | Ordered shutdown | Ordered graceful shutdown. Don't let hard shutdown burn a retry attempt. `Context.WithoutCancel` and database shutdown ordering. Why `app.App.Serve` waits on `Broker.WaitDrained` before `Consumer.Close` | `internal/app` ordered shutdown (milestone) |
| [**41**](day-41.md) | Containers and memory limits | Container CPU and memory limits. `GOMEMLIMIT` is a soft target, not a hard cap. Missing cgroup files and `"max"` containers. Untyped float constants vs runtime conversion | Cgroup memlimit, chaos tags, and flight recorder |
| [**42**](day-42.md) | Fault injection and incident labs | Fault injection behind a build tag. Continuous flight recording vs always-on tracing. Checking which files actually compiled | Load generator and three incident labs |
| [**43**](day-43.md) | Shipping payd | distroless non-root containers and network separation | Containerfile and Kubernetes manifests (milestone) |

## Part 6 · Distributed systems

`payd` as several replicas: consistency and clocks, leaders and fencing, sharding and quorums, a small Raft, sagas, a shared rate limit, load shedding, gossip and SLOs.

| Day | Topic | You learn | You build |
|---|---|---|---|
| [**44**](day-44.md) | Consistency models and read-your-writes | Consistency models, strongest to weakest. CAP and PACELC, read carefully. Session guarantees with a token | Read-your-writes with a read replica |
| [**45**](day-45.md) | Time and order: Lamport and hybrid logical clocks | Wall clocks lie. Happened-before and Lamport clocks. Hybrid logical clocks | Ordering events across replicas |
| [**46**](day-46.md) | Leader election, leases and fencing tokens | Why one leader. Leases: locks that expire. The paused leader and fencing tokens | One outbox relay across many replicas (milestone) |
| [**47**](day-47.md) | Partitioning and consistent hashing | Why partition, and how. `hash % N` and the reshuffle. The hash ring and virtual nodes | Sharding merchants across replicas |
| [**48**](day-48.md) | Rebalancing and hot keys | Moving data while it serves. The race that loses a write. Hot keys | Moving a shard while it serves traffic |
| [**49**](day-49.md) | Replication and quorums | Leaders or no leader. N, R and W. Conflicts, read repair and anti-entropy | A replicated key-value store with read repair (milestone) |
| [**50**](day-50.md) | Raft, part 1: terms and elections | What consensus buys you. Terms, roles and votes. One goroutine owns the state | Leader election on a simulated network |
| [**51**](day-51.md) | Raft, part 2: log replication | AppendEntries and the log matching property. When an entry is committed. Messages that share memory | Replicating commands |
| [**52**](day-52.md) | Raft, part 3: failures and deterministic testing | What a crash may forget. Deterministic simulation. What this Raft leaves out | Partitions and crashes under `synctest` (milestone) |
| [**53**](day-53.md) | Two-phase commit and sagas | Two-phase commit and why it blocks. Sagas and compensations. Crashes, retries and keys | A refund saga with compensations |
| [**54**](day-54.md) | Distributed rate limiting | Limits multiply with replicas. One bucket in Redis, atomically. Whose clock, and what if Redis is down | A Redis token bucket shared by replicas |
| [**55**](day-55.md) | Backpressure, load shedding and timeout budgets | Why overload collapses. Shed early and cheaply. Deadlines across hops | Shedding load before it cascades (milestone) |
| [**56**](day-56.md) | Failure detection and membership | Slow or dead? You can't tell. Heartbeats spread by gossip. Restarts and incarnations | Heartbeats and a small gossip protocol |
| [**57**](day-57.md) | SLOs, error budgets and tracing across hops | SLIs, SLOs and error budgets. Burn rates and alerts that mean something. Tracing across hops | An SLO tracker and alert for `payd` (milestone) |

## Part 7 · Interview practice

The rounds that decide offers, done against a clock with model answers: three system designs, live coding, a take-home, debugging and the `payd` walkthrough.

| Day | Topic | You learn | You practise |
|---|---|---|---|
| [**58**](day-58.md) | System design: a payments API at ten times the traffic | How a design round is scored. The 45-minute shape. Numbers to know | `payd` at ten times the traffic, on paper |
| [**59**](day-59.md) | System design: a rate limiter and a notification service | The rate limiter in ten minutes. What makes notifications hard | A notification service |
| [**60**](day-60.md) | System design: a distributed job queue and scheduler | Job queue guarantees. Leases and retries. Cron at scale | A job queue with delayed and recurring jobs |
| [**61**](day-61.md) | Live coding: concurrency problems under `-race` | How the round is scored. Five concurrency patterns. Leaks | Two of four problems against tests |
| [**62**](day-62.md) | Take-home: a small service from an empty folder | A take-home brief, planned and skeletoned | A stock reservation service, with README |
| [**63**](day-63.md) | Debugging and the five-minute `payd` walkthrough | Debugging out loud. Tools by symptom | Three bugs. The five-minute walkthrough |

Concept sections have **Try it** programs you can run and edit right on the
page. The build sessions need a real Go toolchain, in
[Codespaces](../setup.md#codespaces) or on your machine.

[Start Day 1](day-01.md){ .md-button .md-button--primary }

## Before Day 1

1. Read [Day 0](day-00.md) if Go syntax is new to you. The **syntax lookup**
   in the header searches it from any page.
2. Work through [Setup](../setup.md): either open the course in GitHub
   Codespaces (nothing to install), or install Go 1.26.11, golangci-lint and
   Podman locally. Then create your `payd` workspace with one command.
3. Read [how to read this course](../conventions.md) once.
4. Skim the [capstone overview](../capstone/index.md) so you know where the
   course is heading.
