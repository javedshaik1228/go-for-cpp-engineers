# Day 14 · Production and war stories

Yesterday `payd` gained leased webhook delivery and ordered shutdown. Today
you pack the service into a minimal non-root container image that respects
Linux cgroup CPU and memory limits, gate runtime fault injection safely behind a
`chaos` build tag, run a load generator against three profiling and flight
recorder incident labs, and assemble everything into the five-minute
architecture walkthrough.

| | Session | What you do |
|---|---|---|
| S1 | [Concepts](#s1-concepts) | Container-aware `GOMAXPROCS` (Go 1.25+), cgroup `memory.max` -> `GOMEMLIMIT`, distroless non-root images, `//go:build chaos`, `runtime/trace.FlightRecorder` |
| S2 | [Internals and gotchas](#s2-internals-and-gotchas) | Soft vs hard memory limits, why admin `:9090` stays off the Service, compile-time dead-code elimination, rolling trace windows |
| S3 | [Build: cgroup memlimit, chaos tags, and flight recorder](#s3-cgroup-memlimit-chaos-tags-and-flight-recorder) | `internal/memlimit`, `internal/chaos`, `obs.TailWatcher` |
| S4 | [Build: load generator and three incident labs](#s4-load-generator-and-three-incident-labs) | `cmd/load`, pprof goroutine/heap labs, `FlightRecorder` tail-spike lab |
| S5 | [Build: Containerfile and Kubernetes manifests](#s5-containerfile-and-kubernetes-manifests) | Multi-stage `Containerfile`, `deploy/payd-pod.yaml`, `deploy/k8s/` |
| S6 | [Drill](#s6-drill) | The 5-minute `payd` walkthrough |

**By the end of today** `go test -race ./...` and `go test -tags=chaos -race
./...` are green, default builds omit all fault injection code, `payd` reads
cgroup v2 `memory.max` to configure `debug.SetMemoryLimit`, and you can
diagnose goroutine leaks, allocation spikes, and rare tail latency using
`pprof` and `runtime/trace.FlightRecorder`.

| C++ you know | Go you'll use today |
|---|---|
| `jemalloc` arena / RSS budget | `debug.SetMemoryLimit` set to 90% of cgroup v2 `/sys/fs/cgroup/memory.max` |
| `#ifdef ENABLE_FAULT_INJECTION` | Build tags: `//go:build chaos` (`chaos.go`) vs `//go:build !chaos` (`noop.go`) |
| `perf` + always-on LTTng ring buffer | `net/http/pprof` + Go 1.25+ `runtime/trace.FlightRecorder` |
| Static glibc/musl binary in scratch container | `CGO_ENABLED=0` multi-stage build onto `gcr.io/distroless/static-debian12:nonroot` |

---

## S1 · Concepts {#s1-concepts}

20 minutes. Read carefully; production defaults catch real teams off guard.

### Container CPU and memory limits

<div class="illo" data-illo="cpu-limits"></div>

<div class="illo" data-illo="memlimit"></div>

A container gives your service a CPU budget per period and a hard memory
ceiling. Go 1.25 sizes `GOMAXPROCS` from the CPU limit; `GOMEMLIMIT` tells
the collector about the memory one.

??? info "What's happening"
    Running a binary inside a 1-vCPU / 256 MiB pod on a 64-core host used to bite
    Go services in two ways:

    1. **CPU throttling and scheduler thrash (`GOMAXPROCS`).** Prior to Go 1.25,
       the runtime inspected host core count instead of container CPU quotas,
       spinning up 64 OS threads and runnable queues inside a 1-core cgroup.
       Starting in **Go 1.25**, the Go runtime reads cgroup v1/v2 CPU bandwidth
       limits natively at startup and periodically updates `GOMAXPROCS` when quotas
       change dynamically (no third-party `automaxprocs` library required).
    2. **Container OOMKills (`GOMEMLIMIT`).** By default Go targets 100% heap
       growth (`GOGC=100`) without knowing how close RSS is to the container limit,
       so the Linux OOM-killer can `SIGKILL` the pod during a burst. Setting
       `debug.SetMemoryLimit` to **90%** of cgroup v2 `memory.max` gives the GC
       a soft budget so collection ramps up proactively while leaving 10% headroom
       for goroutine stacks, page cache, and runtime metadata.

### Fault injection behind a build tag

Shipping runtime chaos switches in production images creates an availability
risk if an admin endpoint is ever exposed or misconfigured. Putting the real
implementation in `internal/chaos/chaos.go` (`//go:build chaos`) and an empty
stub with `const Enabled = false` in `internal/chaos/noop.go` (`//go:build
!chaos`) guarantees default builds (`go build ./cmd/payd`) eliminate every
chaos hook and route at compile time.

### Distroless non-root containers and network separation

Multi-stage `Containerfile` compiles `payd` statically with `CGO_ENABLED=0`
inside `docker.io/library/golang:1.26.11`, then copies the single binary onto
`gcr.io/distroless/static-debian12:nonroot` (no shell, no `apt`, runs as UID
65532 `nonroot`). In `deploy/k8s/`, the Deployment sets
`readOnlyRootFilesystem: true`, `allowPrivilegeEscalation: false`, and drops
`ALL` Linux capabilities.

Notice `deploy/k8s/service.yaml` exposes **only** port `80 -> 8080`. Port
`9090` stays bound to `127.0.0.1` inside the pod so `/debug/pprof/`,
`/metrics`, `/livez`, and `/readyz` stay isolated from cluster ingress while
kubelet probes still reach them locally.

### Continuous flight recording vs always-on tracing

Full execution traces (`go tool trace`) show exact goroutine wakeups, GC
pauses, network waits, and scheduler runqueues, but keeping `trace.Start`
writing to disk continuously in production adds I/O bloat and megabytes per
second of trace noise. Introduced in Go 1.25, `runtime/trace.FlightRecorder`
keeps an in-memory circular buffer bounded by `MinAge` and `MaxBytes`. When
latency crosses a threshold, calling `WriteTo` snapshots just the last few
seconds leading up to the anomaly.

---

## S2 · Internals and gotchas {#s2-internals-and-gotchas}

20 minutes. Small details that separate green builds from production incidents.

### `GOMEMLIMIT` is a soft target, not a hard cap

`debug.SetMemoryLimit` tells the garbage collector to trigger cycles earlier
to keep total Go runtime memory under budget. It will not rescue a true memory
leak (every object still reachable stays pinned), and the runtime throttles GC
CPU fraction internally so an impossible limit cannot thrash at 100% GC with
zero forward progress. Always keep heap limits aligned with live-set sizing in
Kubernetes (`requests` / `limits`).

### Missing cgroup files and `"max"` containers

Not every environment mounts `/sys/fs/cgroup/memory.max` with an integer
byte count: laptops running natively on macOS or Windows don't have the file,
and unlimited containers contain `"max"`. `memlimit.ApplyFromFile` treats both
`os.IsNotExist` and `"max"` as clean no-ops returning `(0, false, nil)`, and
unit tests must restore the prior limit (`prev := debug.SetMemoryLimit(-1)`)
via `t.Cleanup`.

### Untyped float constants vs runtime conversion

In Go, constant `float64(536870912) * 0.9` equals `483183820.8`, which the
compiler rejects in a direct `int64(...)` constant conversion because the
product has a fractional part. Keeping `rawBytes` runtime or computing integer
fractions avoids compile failures in unit tests while production uses
`int64(float64(bytes) * fraction)` cleanly.

!!! example "Try it: exact constants, inexact floats"
    Why the constant expression doesn't compile and the runtime one does.
    Press **Run**, or **Edit** to change it first.

    ```go title="examples/tryit/day14-constants/main.go"
    --8<-- "examples/tryit/day14-constants/main.go"
    ```

### Checking which files actually compiled

Whenever a package splits code behind `//go:build` constraints, verify what
each build compiles instead of trusting assumptions:

```sh
go list -f '{{.GoFiles}}' ./internal/chaos             # [noop.go]
go list -tags=chaos -f '{{.GoFiles}}' ./internal/chaos # [chaos.go]
```

---

## S3–S5 · Build {#s3-s5-build}

About 60 minutes across implementation, the three incident labs, and
container/Kubernetes manifests.

### Start

```sh
cd ~/code/payd
"$COURSE/scripts/sync-tests.sh" 14 . cmd/load cmd/payd deploy Containerfile
go test ./...
```

Synced in full today: `cmd/load`, `cmd/payd`, `deploy/` (`payd-pod.yaml`,
`dev-deps.yaml`, `k8s/`), and `Containerfile`. If Day 13 isn't finished,
`"$COURSE/scripts/checkpoint.sh" 13 .` restores Day 13 cleanly.

### The API to implement

```go
// internal/memlimit
const (
    DefaultCgroupPath = "/sys/fs/cgroup/memory.max"
    DefaultFraction   = 0.9
)
func Apply(fraction float64) (limit int64, applied bool, err error)
func ApplyFromFile(path string, fraction float64) (int64, bool, error)

// internal/chaos
// Built only with -tags=chaos (chaos.go); default (!chaos) builds use noop.go.
const Enabled bool
var ErrInjected error
type Injector struct{ /* ... */ }
func New() *Injector
func (i *Injector) RegisterRoutes(mux *http.ServeMux)
func (i *Injector) Inject(ctx context.Context, point string) error

// internal/obs (addition)
type TailWatcher struct{ /* ... */ }
func NewTailWatcher(minAge time.Duration, maxBytes uint64, threshold time.Duration) *TailWatcher
func (tw *TailWatcher) Start() error
func (tw *TailWatcher) Stop()
func (tw *TailWatcher) Enabled() bool
func (tw *TailWatcher) RecordDuration(elapsed time.Duration, w io.Writer) (bool, error)
```

Rules the tests check:

- **`memlimit`.** Missing file and `"max"` return `(0, false, nil)`. A valid
  numeric `536870912` sets 90% (`483183820`) via `debug.SetMemoryLimit`. Invalid
  file content or fraction > 1 returns an error.
- **`chaos` (both tags).** Without `-tags=chaos`, `chaos.Enabled == false` and
  `Inject` is a nil-safe no-op. With `-tags=chaos`, `chaos.Enabled == true`,
  `POST /debug/chaos` configures latency/errors/hold goroutines/allocations,
  canceled contexts abort delays immediately, `DELETE /debug/chaos` clears
  faults, and short held goroutines exit with zero leaks (`goleak`).
- **`obs.TailWatcher`.** Starts `trace.FlightRecorder`, ignores durations under
  `threshold`, writes one valid Go execution trace (`"go 1."` prefix) when a
  slow duration occurs, and skips duplicate writes in the same capture state.
- **`cmd/load`.** Concurrent POST workers attach unique `Idempotency-Key`
  headers and compute exact HTTP status totals plus monotonic `p50 <= p95 <=
  p99 <= max` latency summaries.

### S3 · Cgroup memlimit, chaos tags, and flight recorder {#s3-cgroup-memlimit-chaos-tags-and-flight-recorder}

Write `internal/memlimit/memlimit.go`, `internal/chaos/{noop,chaos}.go`, and
`internal/obs/flight.go`, and verify both default and `chaos` builds:

```sh
go test -race ./internal/memlimit ./internal/chaos ./internal/obs
go test -tags=chaos -race ./internal/chaos ./cmd/payd
```

### S4 · Load generator and three incident labs {#s4-load-generator-and-three-incident-labs}

Build `cmd/load` and run `payd` with `-tags=chaos` in a local terminal against
`127.0.0.1:9090` to practice all three production incident labs:

```sh
# terminal 1: run chaos-enabled payd (only for local lab use)
go run -tags=chaos ./cmd/payd

# terminal 2: baseline load
go run ./cmd/load -workers 8 -duration 5s
```

1. **Incident Lab 1 · Goroutine pile-up (`pprof` goroutine profile).**
   Inject a 5-second parked goroutine and 50ms latency per authorization:
   ```sh
   curl -s -X POST http://127.0.0.1:9090/debug/chaos \
     -d '{"point":"acquirer.authorize","latency_ms":50,"hold_ms":5000}'
   go run ./cmd/load -workers 16 -duration 4s &
   curl -s 'http://127.0.0.1:9090/debug/pprof/goroutine?debug=2' | head -n 45
   go tool pprof -top http://127.0.0.1:9090/debug/pprof/goroutine
   ```
   Look at the top frame in `pprof`: the parked timer goroutines stack up at
   `chaos.(*Injector).Inject`, while HTTP request handlers sit idle waiting on
   the acquirer delay. Clear it afterward with `curl -X DELETE
   http://127.0.0.1:9090/debug/chaos`.

2. **Incident Lab 2 · Allocation storm and memory limit (`pprof` heap).**
   Inject 1 MiB of temporary allocations per request:
   ```sh
   curl -s -X POST http://127.0.0.1:9090/debug/chaos \
     -d '{"point":"acquirer.authorize","alloc_bytes":1048576}'
   go run ./cmd/load -workers 8 -duration 5s
   go tool pprof -top -sample_index=alloc_space http://127.0.0.1:9090/debug/pprof/heap
   curl -s http://127.0.0.1:9090/metrics | grep -E 'go_memstats|payd_http_request_duration'
   ```
   Compare `alloc_space` (total churn triggering GC CPU) against
   `inuse_space` (live heap retained after GC), and see how `memlimit` keeps
   heap targets inside the container ceiling.

3. **Incident Lab 3 · Rare tail spike (`runtime/trace.FlightRecorder`).**
   Run `obs.TailWatcher` (`go test -v ./internal/obs -run Flight`) or trigger a
   snapshot from `FlightRecorder.WriteTo(f)` when latency crosses threshold,
   then open the captured trace file with Go's trace viewer:
   ```sh
   go test -race -v ./internal/obs -run TestTailWatcherCapturesFlightTraceOnSlowOp
   # When debugging a written trace snapshot in production:
   # go tool trace flight.trace
   ```
   Unlike coarse 10ms CPU sampling, `FlightRecorder` shows exact scheduler
   delays, mutex contention, and GC mark-assist pauses inside the few seconds
   right before a p99 spike.

### S5 · Containerfile and Kubernetes manifests {#s5-containerfile-and-kubernetes-manifests}

Review `Containerfile`, `deploy/payd-pod.yaml`, and `deploy/k8s/`. Verify all
builds cleanly with default and `integration` / `chaos` tags:

```sh
go test -race -count=1 ./...
go test -tags=chaos -race -count=1 ./...
go test -tags=integration -c ./internal/pgstore ./migrations ./internal/merchant
```

If Podman is installed, build the static image and test the pod locally:

```sh
podman build -t localhost/payd:day14 -f Containerfile .
podman kube play --replace deploy/payd-pod.yaml
curl -s http://127.0.0.1:8080/v1/balance -H 'Authorization: Bearer payd_sk_test_dev_m42'
podman kube down deploy/payd-pod.yaml
```

??? example "Today's tests"

    === "memlimit/memlimit_test.go"

        ```go
        --8<-- "solutions/day14/internal/memlimit/memlimit_test.go"
        ```

    === "chaos/noop_test.go"

        ```go
        --8<-- "solutions/day14/internal/chaos/noop_test.go"
        ```

    === "chaos/chaos_test.go"

        ```go
        --8<-- "solutions/day14/internal/chaos/chaos_test.go"
        ```

    === "obs/flight_test.go"

        ```go
        --8<-- "solutions/day14/internal/obs/flight_test.go"
        ```

    === "cmd/load/main_test.go"

        ```go
        --8<-- "solutions/day14/cmd/load/main_test.go"
        ```

??? tip "Hint 1: safe memlimit startup without breaking non-Linux hosts"
    Keep `ApplyFromFile` decoupled from `DefaultCgroupPath` so unit tests use
    `t.TempDir()`. Treat `os.IsNotExist` and trimmed `"max"` as `(0, false,
    nil)` so local laptops and unlimited pods keep Go's default unbounded
    soft limit.

??? tip "Hint 2: compile-time removal with build tags"
    Keep identical exported types (`Injector`) and signatures (`RegisterRoutes`,
    `Inject`, `Enabled`) in `noop.go` (`//go:build !chaos`) and `chaos.go`
    (`//go:build chaos`). Because `Enabled` is an untyped/constant `false` in
    default builds, `if chaos.Enabled { ... }` in `cmd/payd/main.go` drops the
    chaos wrapper cleanly with zero runtime checks.

??? tip "Hint 3: one-shot snapshot in FlightRecorder"
    Guard `captured` behind a mutex in `TailWatcher.RecordDuration` so the
    first request crossing `threshold` drains `WriteTo` once instead of writing
    overlapping trace snapshots under a concurrent stampede.

??? success "Reference solution"

    === "memlimit/memlimit.go"

        ```go
        --8<-- "solutions/day14/internal/memlimit/memlimit.go"
        ```

    === "chaos/noop.go"

        ```go
        --8<-- "solutions/day14/internal/chaos/noop.go"
        ```

    === "chaos/chaos.go"

        ```go
        --8<-- "solutions/day14/internal/chaos/chaos.go"
        ```

    === "obs/flight.go"

        ```go
        --8<-- "solutions/day14/internal/obs/flight.go"
        ```

    === "cmd/load/main.go"

        ```go
        --8<-- "solutions/day14/cmd/load/main.go"
        ```

    === "Containerfile"

        ```dockerfile
        --8<-- "solutions/day14/Containerfile"
        ```

    === "deploy/payd-pod.yaml"

        ```yaml
        --8<-- "solutions/day14/deploy/payd-pod.yaml"
        ```

    === "deploy/k8s/deployment.yaml"

        ```yaml
        --8<-- "solutions/day14/deploy/k8s/deployment.yaml"
        ```

    === "deploy/k8s/service.yaml"

        ```yaml
        --8<-- "solutions/day14/deploy/k8s/service.yaml"
        ```

    === "deploy/k8s/secret.yaml"

        ```yaml
        --8<-- "solutions/day14/deploy/k8s/secret.yaml"
        ```

Commit when everything is green:

```sh
git add -A && git commit -m "Day 14: memlimit, chaos build tags, load tool, FlightRecorder, Containerfile"
```

---

## S6 · Drill {#s6-drill}

20 minutes. Set the timer, deliver the full architecture summary out loud in
five minutes cleanly on the clock, then compare against the
[5-minute walkthrough](../interview/walkthrough.md).

> Walk me through `payd` from scratch in five minutes: requirements,
> concurrency and consistency guarantees, failure handling, events, and
> production operations.

??? note "Model answer"
    **What's being tested.** Whether all 14 days cohere into one crisp systems
    story under time pressure, without getting lost in package trivia.

    **Senior-level 5-minute pacing** (full breakdown in
    [walkthrough.md](../interview/walkthrough.md)):

    1. **0:00 Problem and constraints.** Integer minor units (`money.Amount`,
       overflow-checked math), double-entry balanced ledger (`Asset`,
       `Liability`, `Revenue`, `NoOverdraft`), explicit state machine.
    2. **0:30 Edge and auth.** Middleware chain (`RequestID`, route-labeled
       RED `Observe`, `Recover`, hashed API keys + singleflight/LRU + Redis L2
       with TTL jitter, integer GCRA `RateLimit`, strict JSON decoding +
       `problem+json`).
    3. **1:00 Risk fan-out.** Parallel risk checkers over gRPC (`errgroup` +
       `context`, hedged replicas with 50ms stagger, partial failure fails open
       below `FailClosedAt` and closed at or above).
    4. **1:45 Acquirer routing.** Explicit gRPC error taxonomy (`Unavailable`
       fails over to next bank; timeout / `Unknown` / `Internal` retries the
       *same* bank with the *same* key), atomic CAS state machine circuit
       breakers, full jitter backoff. Authorize is never hedged.
    5. **2:30 Data correctness.** Edge `idempotency_keys` (`409` in-flight,
       `422` mismatch, recovery points + bank pinning); Postgres `Ledger` locks
       accounts in sorted ID order (`FOR UPDATE`) and checks overdrafts before
       posting; `Transactor` combines `Payments.Update` (first, version CAS),
       `Ledger.Post`, and `Outbox.Append` in one ACID transaction.
    6. **3:30 Events and webhooks.** Outbox relay (`FOR UPDATE SKIP LOCKED`,
       post-commit notify) -> FNV-1a partitioned broker with consumer groups ->
       idempotent `webhook_deliveries` (`ON CONFLICT DO NOTHING`) -> leased
       dispatcher (`workpool`, per-merchant bulkhead, HMAC `t=...,v1=...`, full
       jitter + DLQ).
    7. **4:15 Operations.** Ordered `SIGTERM` shutdown (readiness flip -> HTTP
       shutdown -> gRPC graceful stop -> relay/broker/dispatcher drain -> pools
       last); distroless non-root static binary, Go 1.25+ cgroup `GOMAXPROCS`
       + 90% `GOMEMLIMIT`, `pprof` + `FlightRecorder`, `chaos` behind build tags.

    **Follow-ups to expect.** Keep one concrete story ready from your own
    profiling or Postgres runs: e.g. cutting `Ledger.Post` allocations from 8
    to 3 via stack-allocated pending arrays, GCRA integer nanosecond arithmetic
    eliminating float bucket drift, or locking accounts in sorted order under
    `FOR UPDATE` stopping deadlocks.

    **Where it comes up.** System design + Go architecture interviews across
    every target company on [companies.md](../interview/companies.md); finish by
    drilling [rapid-fire.md](../interview/rapid-fire.md) under two minutes per
    topic.

---

## Wrap-up

**Course complete.** All 14 days of `payd` are built, tested under `-race`, and
tied together from domain money types through production containers and
incident profiling. Next step: run through [the interview checklist](../interview/index.md),
[the 5-minute walkthrough](../interview/walkthrough.md), and [rapid-fire drills](../interview/rapid-fire.md).

**Further reading** (all free and official):

- [Go blog & release notes: Container-aware `GOMAXPROCS` (Go 1.25)](https://go.dev/doc/go1.25)
- [Go runtime guide to the garbage collector (`GOMEMLIMIT`)](https://go.dev/doc/gc-guide)
- [Go standard library: `runtime/trace.FlightRecorder`](https://pkg.go.dev/runtime/trace#FlightRecorder) and [`net/http/pprof`](https://pkg.go.dev/net/http/pprof)
- [GoogleContainerTools/distroless (`static-debian12:nonroot`)](https://github.com/GoogleContainerTools/distroless)

**New rows for the [C++ → Go reference](../reference/index.md):**
container heap soft limit → `debug.SetMemoryLimit` from `/sys/fs/cgroup/memory.max`;
conditional debug/chaos hooks → `//go:build chaos` vs `//go:build !chaos`;
always-on rolling execution trace → `runtime/trace.FlightRecorder`; static
non-root container → `CGO_ENABLED=0` + `gcr.io/distroless/static-debian12:nonroot`.
