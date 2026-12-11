# Day 41 · Containers and memory limits

Yesterday `payd` gained leased webhook delivery and ordered shutdown. Today you do four things:

1. Pack the service into a minimal non-root container image that respects Linux cgroup CPU and memory limits.
2. Put runtime fault injection safely behind a `chaos` build tag.
3. Run a load generator against three profiling and flight recorder incident labs.
4. Put everything together into the five-minute architecture walkthrough.

| | Session | What you do |
|---|---|---|
| S1 | [Learn](#s1-learn) | Container CPU and memory limits. `GOMEMLIMIT` is a soft target, not a hard cap. Missing cgroup files and `"max"` containers. Untyped float constants vs runtime conversion |
| S2 | [Build](#s2-build) | Cgroup memlimit, chaos tags, and flight recorder |
| S3 | [Finish and explain](#s3-finish-and-explain) | Get today's tests green, then answer one question out loud |

**By the end of today** `payd` reads its container's memory limit and sets `GOMEMLIMIT` from it, and you can explain `GOMAXPROCS` in a container.

| C++ you know | Go you'll use today |
|---|---|
| `jemalloc` arena / RSS budget | `debug.SetMemoryLimit` set to 90% of cgroup v2 `/sys/fs/cgroup/memory.max` |
| `#ifdef ENABLE_FAULT_INJECTION` | Build tags: `//go:build chaos` (`chaos.go`) vs `//go:build !chaos` (`noop.go`) |
| `perf` + always-on LTTng ring buffer | `net/http/pprof` + Go 1.25+ `runtime/trace.FlightRecorder` |
| Static glibc/musl binary in scratch container | `CGO_ENABLED=0` multi-stage build onto `gcr.io/distroless/static-debian12:nonroot` |

---

## S1 · Learn {#s1-learn}

20 minutes. Read, and run the snippets that look surprising.

### Container CPU and memory limits

<div class="illo" data-illo="cpu-limits"></div>

<div class="illo" data-illo="memlimit"></div>

A container gives your service a CPU budget per period and a hard memory
ceiling. Go 1.25 sizes `GOMAXPROCS` from the CPU limit. `GOMEMLIMIT` tells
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

### `GOMEMLIMIT` is a soft target, not a hard cap

`debug.SetMemoryLimit` tells the garbage collector to trigger cycles earlier
to keep total Go runtime memory under budget. It will not rescue a true
memory leak: every object still reachable stays pinned. And the runtime
limits the GC's CPU fraction internally, so an impossible limit can't thrash
at 100% GC with zero forward progress. Always keep heap limits aligned with
live-set sizing in Kubernetes (`requests` / `limits`).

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

---

## S2 · Build {#s2-build}

20 minutes.

### Start

```sh
cd ~/code/payd
course sync 41 . cmd/load cmd/payd deploy Containerfile
go test ./...
```

Synced in full today: `cmd/load`, `cmd/payd`, `deploy/` (`payd-pod.yaml`,
`dev-deps.yaml`, `k8s/`), and `Containerfile`. If Day 40 isn't finished,
`course checkpoint 40 .` restores Day 40 cleanly.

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

### Cgroup memlimit, chaos tags, and flight recorder {#s3-cgroup-memlimit-chaos-tags-and-flight-recorder}

Write `internal/memlimit/memlimit.go`, `internal/chaos/{noop,chaos}.go`, and
`internal/obs/flight.go`, and check both default and `chaos` builds:

```sh
go test -race ./internal/memlimit ./internal/chaos ./internal/obs
go test -tags=chaos -race ./internal/chaos ./cmd/payd
```

---

## S3 · Finish and explain {#s3-finish-and-explain}

20 minutes.

Finish today's build step until its tests pass. Then answer the question out loud, as you would to a colleague or an interviewer. Take three or four minutes, then open the model answer to compare.

> What goes wrong when a Go service runs in a container with a CPU limit and a memory limit, and what do you set?

??? note "Model answer"
    1. **CPU:** Go 1.25 and later set `GOMAXPROCS` from the container's CPU limit. Older versions used the host's core count and got throttled.
    2. **Memory:** the kernel kills the process at the memory limit, while the GC by default only reacts to heap growth. Set `GOMEMLIMIT` to roughly 90% of the limit.
    3. **It's a soft limit:** with too much live data the GC thrashes rather than stopping you, so alert on GC CPU too.
    4. **Read the limit from the cgroup files,** handling `max` (no limit) and missing files on non-container hosts.

## Wrap-up

Next: [Day 42 · Fault injection and incident labs](day-42.md), which carries on from here.
