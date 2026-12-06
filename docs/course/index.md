# Course overview

Fourteen days, six 20-minute sessions each. Week 1 is the language, the runtime
and concurrency; week 2 turns `payd` into a production service. Every day ends
with `go test -race ./...` green and one interview drill answered out loud.

| Day | Go topics (C++ anchor) | `payd` milestone | Drill |
|---|---|---|---|
| [**0**](day-00.md) | Every piece of Go syntax the course uses, from reading a declaration to tests, each next to its C++ equivalent and the official docs | None | None |
| [**1**](day-01.md) | Modules and packages (translation units, CMake), zero values (constructors), methods, errors as values (`std::expected`), `errors.AsType` | Repo scaffold; `money`: int64 minor units, ISO 4217 exponents, overflow-checked math, fuzz test | Sentinel vs typed vs wrapped errors |
| [**2**](day-02.md) | Slices (`std::span` + `std::vector`), `append` growth and aliasing, `s[a:b:c]`, Swiss-table maps (`absl::flat_hash_map`), strings and runes, iterators (C++20 ranges) | In-memory double-entry ledger with a history iterator; aliasing bug hunt | What happens when a callee appends to your slice |
| [**3**](day-03.md) | Interfaces and itabs (vtables), implicit satisfaction (concepts), typed nil, embedding (inheritance), generics (templates) | `ledger.Store` interface; payment state machine | The typed-nil error bug |
| [**4**](day-04.md) | Escape analysis, the Green Tea GC, `GOGC`/`GOMEMLIMIT`, `sync.Pool`, `weak` and `AddCleanup` (`weak_ptr`, destructors), `defer`/`panic`/`recover` (exceptions), pprof | Profile and cut allocations in posting; allocation budget test | Memory growth with periodic p99 spikes |
| [**5**](day-05.md) | The GMP scheduler, netpoller (epoll/kqueue, Asio), preemption, growable stacks (stackless coroutines), channels and `select`, `-race` (TSan) | Fix a data race; risk-check fan-out v1 | Blocking syscall vs network read |
| [**6**](day-06.md) | `context` (`std::stop_token`), `errgroup.SetLimit`, goroutine leaks, goleak, `testing/synctest` | Fan-out v2 with deadlines, bounded concurrency and hedging; generic worker pool | A bounded worker pool that can't leak |
| [**7**](day-07.md) | `sync.Mutex` specifics, `RWMutex`, `OnceValue`, atomics without `memory_order`, the Go memory model, false sharing, singleflight | Generic LRU+TTL cache with a singleflight loader | Thread-safe LRU/TTL cache and stampedes |
| [**8**](day-08.md) | TCP and deadlines, `io` composition (iostreams), `net/http` server, middleware and timeouts, JSON hardening, client connection pooling, slog, metrics | REST API, API-key auth, token-bucket rate limiter, runnable `cmd/payd` | A new `http.Client` per request |
| [**9**](day-09.md) | Protobuf and gRPC, interceptors, deadlines, status codes, retries with backoff and jitter, circuit breakers, hedging safety, OpenTelemetry | gRPC risk and bank simulators; breaker-guarded acquirer routing | Why hedge risk checks but never a charge |
| [**10**](day-10.md) | pgx and `database/sql` pools, isolation levels, `SELECT … FOR UPDATE`, serializable retries, composite indexes, `EXPLAIN`, testcontainers on Podman | Postgres store with a shared conformance suite | Two concurrent debits overdraw an account |
| [**11**](day-11.md) | Idempotency keys and recovery points, request fingerprints, go-redis cache-aside, TTL jitter | Idempotent `POST /v1/payments`; Redis second-level cache | Idempotency end to end, crash included |
| [**12**](day-12.md) | Dual writes, transactional outbox, `SKIP LOCKED`, at-least-once delivery, idempotent consumers, Kafka by design | Outbox relay, partitioned in-memory broker, idempotent consumer | Why not publish right after commit |
| [**13**](day-13.md) | Leased worker pools, bulkheads, HMAC signatures, dead-letter queues, graceful shutdown | Signed webhook delivery; ordered shutdown | `SIGTERM` in the middle of a delivery |
| [**14**](day-14.md) | pprof war stories, flight recorder, multi-stage container builds, `GOMAXPROCS`/`GOMEMLIMIT` under cgroups, probes | Three incidents diagnosed; container image and pod YAML | The 5-minute `payd` walkthrough |

All 14 days link from the **Day** column and the sidebar. Concept sections
have **Try it** programs you can run and edit right on the page; the build
sessions need a real Go toolchain, in [Codespaces](../setup.md#codespaces)
or on your machine.
[Start Day 1](day-01.md){ .md-button .md-button--primary }

## Before Day 1

1. Read [Day 0](day-00.md) if Go syntax is new to you. The **syntax lookup**
   in the header searches it from any page.
2. Work through [Setup](../setup.md): either open the course in GitHub
   Codespaces (nothing to install) or install Go 1.26.11, golangci-lint and
   Podman locally, and create your `payd` workspace with one command.
3. Read [how to read this course](../conventions.md) once.
4. Skim the [capstone overview](../capstone/index.md) so you know where the
   two weeks are heading.
