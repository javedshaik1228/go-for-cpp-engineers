# Day 42 · Fault injection and incident labs

Today you break `payd` on purpose: faults behind a build tag, a load generator, and three incident labs you diagnose with the flight recorder and pprof.

| | Session | What you do |
|---|---|---|
| S1 | [Learn](#s1-learn) | Fault injection behind a build tag; Continuous flight recording vs always-on tracing; Checking which files actually compiled |
| S2 | [Build](#s2-build) | Load generator and three incident labs |
| S3 | [Finish and explain](#s3-finish-and-explain) | Get today's tests green, then answer one question out loud |

**By the end of today** you've diagnosed three injected incidents from their traces and profiles, and you can explain how the flight recorder helps.

---

## S1 · Learn {#s1-learn}

20 minutes. Read, and run the snippets that look surprising.

### Fault injection behind a build tag

Shipping runtime chaos switches in production images creates an availability
risk if an admin endpoint is ever exposed or misconfigured. Putting the real
implementation in `internal/chaos/chaos.go` (`//go:build chaos`) and an empty
stub with `const Enabled = false` in `internal/chaos/noop.go` (`//go:build
!chaos`) guarantees default builds (`go build ./cmd/payd`) eliminate every
chaos hook and route at compile time.

### Continuous flight recording vs always-on tracing

Full execution traces (`go tool trace`) show exact goroutine wakeups, GC
pauses, network waits, and scheduler runqueues, but keeping `trace.Start`
writing to disk continuously in production adds I/O bloat and megabytes per
second of trace noise. Introduced in Go 1.25, `runtime/trace.FlightRecorder`
keeps an in-memory circular buffer bounded by `MinAge` and `MaxBytes`. When
latency crosses a threshold, calling `WriteTo` snapshots just the last few
seconds leading up to the anomaly.

---

### Checking which files actually compiled

Whenever a package splits code behind `//go:build` constraints, verify what
each build compiles instead of trusting assumptions:

```sh
go list -f '{{.GoFiles}}' ./internal/chaos             # [noop.go]
go list -tags=chaos -f '{{.GoFiles}}' ./internal/chaos # [chaos.go]
```

---

---

## S2 · Build {#s2-build}

20 minutes.

You synced the tests for this stretch on [Day 41](day-41.md#s2-build). If Day 41 isn't green yet, finish it first.

### Load generator and three incident labs {#s4-load-generator-and-three-incident-labs}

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

---

## S3 · Finish and explain {#s3-finish-and-explain}

20 minutes.

Finish today's build step until its tests pass. Then answer the question out loud, as you would to a colleague or an interviewer, in three or four minutes, and open the model answer to compare.

> A service's p99 latency spikes for a few seconds every few minutes. How would you find out why?

??? note "Model answer"
    1. **Correlate first:** does it line up with GC cycles, deploys, cron jobs, or traffic bursts? Check GC and scheduler metrics alongside latency.
    2. **Capture the moment:** a continuous flight recorder keeps the last seconds of execution trace in memory, so you can dump it right after a spike.
    3. **Read the trace and profiles:** look for GC assists, lock contention, goroutines blocked on a pool, or a stop-the-world pause.
    4. **Then reproduce** under load with the fault isolated, and fix the cause, not the symptom.

## Wrap-up

Next: [Day 43 · Shipping payd](day-43.md), which carries on from here.
