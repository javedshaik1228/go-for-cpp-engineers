# Reading list

Free and official sources only. They are the Go project's docs and blog, the
libraries' own documentation, and a few primary sources for the
distributed-systems patterns. Grouped by topic, with the days they support.

!!! tip "Start here"
    ★ marks the eight to read first. Roughly in this order, they are:

    1. Go Slices usage and internals
    2. Code Review Comments
    3. the Go memory model
    4. the GC guide
    5. the diagnostics guide
    6. the Go 1.26 release notes
    7. Brandur Leach on idempotency keys
    8. the AWS Builders' Library article on timeouts and retries.

    Together they cover most of what senior interviews probe.

## Language, spec and style

Days [1](../course/day-01.md), [4](../course/day-04.md) and
[7](../course/day-07.md).

- [The Go Programming Language Specification](https://go.dev/ref/spec). Short
  for a language spec, and the final word on conversions, method sets and
  evaluation order.
- [Effective Go](https://go.dev/doc/effective_go). Still the best tour of
  idiom, but old: it predates modules, generics and iterators.
- ★ [Go Code Review Comments](https://go.dev/wiki/CodeReviewComments). The
  review checklist most Go teams apply, whether they say so or not.
- [Google Go style guide](https://google.github.io/styleguide/go/) and the
  [Uber Go style guide](https://github.com/uber-go/guide/blob/master/style.md).
  Two widely used house styles. Uber's has many concrete do/don't pairs.
- ★ [Go blog: slices, usage and internals](https://go.dev/blog/slices-intro).
  The slice header and `append`, in a few diagrams.
- [Go blog: maps in action](https://go.dev/blog/maps) and
  [Go blog: Swiss Tables maps](https://go.dev/blog/swisstable), the Go 1.24
  implementation.
- [Go blog: strings, bytes, runes and characters](https://go.dev/blog/strings).
- [Go blog: range over function types](https://go.dev/blog/range-functions),
  the Go 1.23 iterators.
- [Go blog: error handling](https://go.dev/blog/error-handling-and-go) and
  [Go blog: working with errors in Go 1.13](https://go.dev/blog/go1.13-errors),
  which introduced `%w`, `errors.Is` and `errors.As`.
- [Go blog: robust generic functions on slices](https://go.dev/blog/generic-slice-functions)
  and [Go blog: deconstructing type parameters](https://go.dev/blog/deconstructing-type-parameters).
- [Go blog: the laws of reflection](https://go.dev/blog/laws-of-reflection).
  How interface values relate to types and values. Useful background for the
  typed-nil bug.

## Modules, toolchains and releases

Day [1](../course/day-01.md), and whenever a version question comes up.

- [Go modules reference](https://go.dev/ref/mod). Minimal version selection,
  `go.mod` directives, the proxy and checksum database.
- [Go toolchains](https://go.dev/doc/toolchain) and
  [Go blog: toolchain management](https://go.dev/blog/toolchain). The `go`
  and `toolchain` lines, and `GOTOOLCHAIN`.
- Release notes: ★ [Go 1.26](https://go.dev/doc/go1.26),
  [Go 1.25](https://go.dev/doc/go1.25), [Go 1.24](https://go.dev/doc/go1.24),
  [Go 1.23](https://go.dev/doc/go1.23), [Go 1.22](https://go.dev/doc/go1.22).
  Each is short. Between them they cover almost every "what's new" question.
- [Go blog: go fix](https://go.dev/blog/gofix) and
  [Go blog: the source-level inliner](https://go.dev/blog/inliner), the
  machinery behind the revamped `go fix` in Go 1.26.
- [Go fuzzing](https://go.dev/doc/security/fuzz/).

## Runtime, memory and performance

Days [10](../course/day-10.md) and [41](../course/day-41.md).

- ★ [A guide to the Go garbage collector](https://go.dev/doc/gc-guide). Pacing,
  `GOGC`, `GOMEMLIMIT`, with interactive graphs. Read it twice.
- ★ [Diagnostics](https://go.dev/doc/diagnostics). Profiling, tracing and
  debugging tools, and when to use which.
- [Go blog: the Green Tea garbage collector](https://go.dev/blog/greenteagc),
  the default collector in Go 1.26.
- [Go blog: allocation optimizations](https://go.dev/blog/allocation-optimizations).
- [Go blog: unique](https://go.dev/blog/unique) and
  [Go blog: cleanups and weak pointers](https://go.dev/blog/cleanups-and-weak),
  for interning, `weak.Pointer` and `runtime.AddCleanup`.
- [Go blog: testing.B.Loop](https://go.dev/blog/testing-b-loop), the Go 1.24
  benchmark loop.
- [Profile-guided optimization](https://go.dev/doc/pgo) and
  [Go blog: PGO](https://go.dev/blog/pgo).
- [Go blog: execution traces](https://go.dev/blog/execution-traces-2024) and
  [Go blog: the flight recorder](https://go.dev/blog/flight-recorder) (Go
  1.25).
- Runtime source, at the exact release the course uses:
  [`mgc.go`](https://github.com/golang/go/blob/go1.26.11/src/runtime/mgc.go)
  (the collector) and
  [`internal/runtime/maps`](https://github.com/golang/go/tree/go1.26.11/src/internal/runtime/maps)
  (Swiss tables). The long comments at the top of `mgc.go` and of
  `map.go` in that directory are the design docs.

## Concurrency

Days [13](../course/day-13.md), [16](../course/day-16.md) and
[19](../course/day-19.md).

- ★ [The Go memory model](https://go.dev/ref/mem). Happens-before, what
  synchronizes with what, and why atomics are sequentially consistent.
  Short, and the vocabulary interviewers use.
- [Data race detector](https://go.dev/doc/articles/race_detector).
- [Go blog: pipelines and cancellation](https://go.dev/blog/pipelines) and
  [Go blog: context](https://go.dev/blog/context). Old, still the clearest
  explanation of why goroutines need a way to stop.
- [Go blog: testing/synctest](https://go.dev/blog/synctest) and
  [Go blog: testing time](https://go.dev/blog/testing-time).
- Runtime source:
  [`proc.go`](https://github.com/golang/go/blob/go1.26.11/src/runtime/proc.go)
  (the scheduler, whose header comment explains G, M and P),
  [`runtime2.go`](https://github.com/golang/go/blob/go1.26.11/src/runtime/runtime2.go)
  (the structs, including `iface` and `eface`) and
  [`chan.go`](https://github.com/golang/go/blob/go1.26.11/src/runtime/chan.go)
  (channels).

## Services: HTTP, gRPC, resilience and observability

Days [22](../course/day-22.md) and [25](../course/day-25.md).

- [Go blog: routing enhancements](https://go.dev/blog/routing-enhancements),
  the Go 1.22 `ServeMux` patterns.
- [Go blog: structured logging with slog](https://go.dev/blog/slog).
- [RFC 9457: problem details for HTTP APIs](https://www.rfc-editor.org/rfc/rfc9457),
  the error format `payd` uses.
- ★ [AWS Builders' Library: timeouts, retries and backoff with jitter](https://aws.amazon.com/builders-library/timeouts-retries-and-backoff-with-jitter/).
  Why retries amplify outages, and how jitter and budgets stop them.
- gRPC guides: [deadlines](https://grpc.io/docs/guides/deadlines/),
  [retry](https://grpc.io/docs/guides/retry/),
  [status codes](https://grpc.io/docs/guides/status-codes/),
  [health checking](https://grpc.io/docs/guides/health-checking/),
  [keepalive](https://grpc.io/docs/guides/keepalive/).
- [Protocol Buffers documentation](https://protobuf.dev/) and
  [Go blog: the protobuf Opaque API](https://go.dev/blog/protobuf-opaque).
- [OpenTelemetry for Go](https://opentelemetry.io/docs/languages/go/).
- Prometheus: [instrumentation practices](https://prometheus.io/docs/practices/instrumentation/)
  and [histograms and summaries](https://prometheus.io/docs/practices/histograms/).

## Data: Postgres, Redis and test containers

Days [28](../course/day-28.md) and [32](../course/day-32.md).

- PostgreSQL:
  [transaction isolation](https://www.postgresql.org/docs/current/transaction-iso.html),
  [explicit locking](https://www.postgresql.org/docs/current/explicit-locking.html),
  [indexes](https://www.postgresql.org/docs/current/indexes.html),
  [using EXPLAIN](https://www.postgresql.org/docs/current/using-explain.html),
  and [`SELECT`](https://www.postgresql.org/docs/current/sql-select.html)
  (the locking clause, including `SKIP LOCKED`). The isolation page explains
  exactly which anomalies each level allows in Postgres, which differs from
  the SQL standard's table.
- [Podman documentation](https://docs.podman.io/) and the
  [testcontainers guide to Podman](https://golang.testcontainers.org/system_requirements/using_podman/).

## Idempotency and events

Days [32](../course/day-32.md) and [35](../course/day-35.md).

- ★ [Brandur Leach: implementing Stripe-like idempotency keys in Postgres](https://brandur.org/idempotency-keys).
  Recovery points, atomic phases and the schema. Day 32 follows it.
- [IETF draft: the Idempotency-Key HTTP header](https://datatracker.ietf.org/doc/draft-ietf-httpapi-idempotency-key-header/)
  and [Stripe: designing robust APIs with idempotency](https://stripe.com/blog/idempotency).
- [Transactional outbox pattern](https://microservices.io/patterns/data/transactional-outbox.html).
- Kafka: [design](https://kafka.apache.org/documentation/#design) (logs,
  partitions, consumer groups) and
  [message delivery semantics](https://kafka.apache.org/documentation/#semantics).

## Production and Kubernetes

Days [38](../course/day-38.md) and [41](../course/day-41.md).

- [Go blog: container-aware GOMAXPROCS](https://go.dev/blog/container-aware-gomaxprocs),
  the Go 1.25 change that retires `automaxprocs`.
- Kubernetes:
  [liveness, readiness and startup probes](https://kubernetes.io/docs/concepts/configuration/liveness-readiness-startup-probes/)
  and [resource management for pods and containers](https://kubernetes.io/docs/concepts/configuration/manage-resources-containers/).

## Library documentation

The packages `payd` depends on, on pkg.go.dev. Read the package overview
and the examples before the day that introduces each one.

| Module | Used for | Day |
|---|---|---|
| [`golang.org/x/sync`](https://pkg.go.dev/golang.org/x/sync) | `errgroup`, `singleflight` | [16](../course/day-16.md), [19](../course/day-19.md) |
| [`go.uber.org/goleak`](https://pkg.go.dev/go.uber.org/goleak) | Goroutine leak checks in tests | [16](../course/day-16.md) |
| [`github.com/google/uuid`](https://pkg.go.dev/github.com/google/uuid) | Time-ordered UUIDv7 resource IDs | [22](../course/day-22.md) |
| [`github.com/prometheus/client_golang`](https://pkg.go.dev/github.com/prometheus/client_golang) | RED metrics | [22](../course/day-22.md) |
| [`google.golang.org/grpc`](https://pkg.go.dev/google.golang.org/grpc) | gRPC clients, servers, interceptors | [25](../course/day-25.md) |
| [`google.golang.org/protobuf`](https://pkg.go.dev/google.golang.org/protobuf) | Generated message types | [25](../course/day-25.md) |
| [`go.opentelemetry.io/otel`](https://pkg.go.dev/go.opentelemetry.io/otel) | Tracing | [25](../course/day-25.md) |
| [`github.com/jackc/pgx/v5`](https://pkg.go.dev/github.com/jackc/pgx/v5) | Postgres driver and `pgxpool` | [28](../course/day-28.md) |
| [`github.com/testcontainers/testcontainers-go`](https://pkg.go.dev/github.com/testcontainers/testcontainers-go) | Throwaway Postgres and Redis in tests | [28](../course/day-28.md) |
| [`github.com/redis/go-redis/v9`](https://pkg.go.dev/github.com/redis/go-redis/v9) | Cache-aside, rate limits | [32](../course/day-32.md) |
