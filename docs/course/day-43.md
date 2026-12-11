# Day 43 · Shipping payd

Today `payd` ships: a small, non-root container image and Kubernetes manifests with probes and resource limits.

| | Session | What you do |
|---|---|---|
| S1 | [Learn](#s1-learn) | distroless non-root containers and network separation |
| S2 | [Build](#s2-build) | Containerfile and Kubernetes manifests |
| S3 | [Finish and explain](#s3-finish-and-explain) | Get today's tests green, then answer one question out loud |

**By the end of today**:

- `go test -race ./...` and `go test -tags=chaos -race ./...` are green.
- Default builds omit all fault injection code.
- `payd` reads cgroup v2 `memory.max` to configure `debug.SetMemoryLimit`.
- You can diagnose goroutine leaks, allocation spikes and rare tail latency with `pprof` and `runtime/trace.FlightRecorder`.

---

## S1 · Learn {#s1-learn}

20 minutes. Read, and run the snippets that look surprising.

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

---

## S2 · Build {#s2-build}

20 minutes.

You synced the tests for this stretch on [Day 41](day-41.md#s2-build). If Day 42 isn't green yet, finish it first.

### Containerfile and Kubernetes manifests {#s5-containerfile-and-kubernetes-manifests}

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
        --8<-- "solutions/day43/internal/memlimit/memlimit_test.go"
        ```

    === "chaos/noop_test.go"

        ```go
        --8<-- "solutions/day43/internal/chaos/noop_test.go"
        ```

    === "chaos/chaos_test.go"

        ```go
        --8<-- "solutions/day43/internal/chaos/chaos_test.go"
        ```

    === "obs/flight_test.go"

        ```go
        --8<-- "solutions/day43/internal/obs/flight_test.go"
        ```

    === "cmd/load/main_test.go"

        ```go
        --8<-- "solutions/day43/cmd/load/main_test.go"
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
        --8<-- "solutions/day43/internal/memlimit/memlimit.go"
        ```

    === "chaos/noop.go"

        ```go
        --8<-- "solutions/day43/internal/chaos/noop.go"
        ```

    === "chaos/chaos.go"

        ```go
        --8<-- "solutions/day43/internal/chaos/chaos.go"
        ```

    === "obs/flight.go"

        ```go
        --8<-- "solutions/day43/internal/obs/flight.go"
        ```

    === "cmd/load/main.go"

        ```go
        --8<-- "solutions/day43/cmd/load/main.go"
        ```

    === "Containerfile"

        ```dockerfile
        --8<-- "solutions/day43/Containerfile"
        ```

    === "deploy/payd-pod.yaml"

        ```yaml
        --8<-- "solutions/day43/deploy/payd-pod.yaml"
        ```

    === "deploy/k8s/deployment.yaml"

        ```yaml
        --8<-- "solutions/day43/deploy/k8s/deployment.yaml"
        ```

    === "deploy/k8s/service.yaml"

        ```yaml
        --8<-- "solutions/day43/deploy/k8s/service.yaml"
        ```

    === "deploy/k8s/secret.yaml"

        ```yaml
        --8<-- "solutions/day43/deploy/k8s/secret.yaml"
        ```

Commit when everything is green:

```sh
git add -A && git commit -m "Day 41: memlimit, chaos build tags, load tool, FlightRecorder, Containerfile"
```

---

---

## S3 · Finish and explain {#s3-finish-and-explain}

20 minutes.

Finish today's build step until its tests pass. Then answer the question out loud, as you would to a colleague or an interviewer. Take three or four minutes, then open the model answer to compare.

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
       fails over to next bank, and timeout / `Unknown` / `Internal` retries the
       *same* bank with the *same* key), atomic CAS state machine circuit
       breakers, full jitter backoff. Authorize is never hedged.
    5. **2:30 Data correctness.** Edge `idempotency_keys` (`409` in-flight,
       `422` mismatch, recovery points + bank pinning). Postgres `Ledger` locks
       accounts in sorted ID order (`FOR UPDATE`) and checks overdrafts before
       posting. `Transactor` combines `Payments.Update` (first, version CAS),
       `Ledger.Post`, and `Outbox.Append` in one ACID transaction.
    6. **3:30 Events and webhooks.** Outbox relay (`FOR UPDATE SKIP LOCKED`,
       post-commit notify) -> FNV-1a partitioned broker with consumer groups ->
       idempotent `webhook_deliveries` (`ON CONFLICT DO NOTHING`) -> leased
       dispatcher (`workpool`, per-merchant bulkhead, HMAC `t=...,v1=...`, full
       jitter + DLQ).
    7. **4:15 Operations.** Ordered `SIGTERM` shutdown (readiness flip -> HTTP
       shutdown -> gRPC graceful stop -> relay/broker/dispatcher drain -> pools
       last). distroless non-root static binary, Go 1.25+ cgroup `GOMAXPROCS`
       + 90% `GOMEMLIMIT`, `pprof` + `FlightRecorder`, `chaos` behind build tags.

    **Follow-ups to expect.** Keep one concrete story ready from your own
    profiling or Postgres runs: e.g. cutting `Ledger.Post` allocations from 8
    to 3 via stack-allocated pending arrays, GCRA integer nanosecond arithmetic
    eliminating float bucket drift, or locking accounts in sorted order under
    `FOR UPDATE` stopping deadlocks.

    **Where it comes up.** System design + Go architecture interviews across
    every target company on [companies.md](../interview/companies.md). Finish by
    drilling [rapid-fire.md](../interview/rapid-fire.md) under two minutes per
    topic.

---

## Wrap-up

**Part 5 is done.** `payd` is built, tested under `-race`, and tied together
from money types to production containers and incident profiling, on one
machine. Part 6 runs it as several replicas. Before you start, try
[the 5-minute walkthrough](../interview/walkthrough.md) once: it's a good
checkpoint for everything so far.

**Further reading** (all free and official):

- [Go blog & release notes: Container-aware `GOMAXPROCS` (Go 1.25)](https://go.dev/doc/go1.25)
- [Go runtime guide to the garbage collector (`GOMEMLIMIT`)](https://go.dev/doc/gc-guide)
- [Go standard library: `runtime/trace.FlightRecorder`](https://pkg.go.dev/runtime/trace#FlightRecorder) and [`net/http/pprof`](https://pkg.go.dev/net/http/pprof)
- [GoogleContainerTools/distroless (`static-debian12:nonroot`)](https://github.com/GoogleContainerTools/distroless)

**New rows for the [C++ → Go reference](../reference/index.md):**
container heap soft limit → `debug.SetMemoryLimit` from `/sys/fs/cgroup/memory.max`.
Conditional debug/chaos hooks → `//go:build chaos` vs `//go:build !chaos`.
Always-on rolling execution trace → `runtime/trace.FlightRecorder`. Static
non-root container → `CGO_ENABLED=0` + `gcr.io/distroless/static-debian12:nonroot`.

Next: [Day 44 · Consistency models and read-your-writes](day-44.md).
