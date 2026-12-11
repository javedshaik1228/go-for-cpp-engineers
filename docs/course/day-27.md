# Day 27 · Tracing and testing gRPC

Today the risk checker moves behind gRPC, and requests get traces across services with OpenTelemetry.

| | Session | What you do |
|---|---|---|
| S1 | [Learn](#s1-learn) | OpenTelemetry in Go. Testing gRPC without ports, and shutting servers down |
| S2 | [Build](#s2-build) | gRPC risk checker, tracing and simulators |
| S3 | [Finish and explain](#s3-finish-and-explain) | Get today's tests green, then answer one question out loud |

**By the end of today**:

- `go test -race ./...` is green.
- `payd` talks over gRPC, with W3C trace propagation, to two hedged `sim risk` processes and two failover `sim acquirer` processes.
- Killing bank `a1` trips its breaker after five failures, and routes payments to `a2`.
- You can defend, out loud, the asymmetry between hedging reads and retrying writes.

---

## S1 · Learn {#s1-learn}

20 minutes. Read, and run the snippets that look surprising.

### OpenTelemetry in Go

`go.opentelemetry.io/otel` splits the API (creating spans, propagating context)
from the SDK (`sdktrace.TracerProvider`, exporters). Libraries and
interceptors call `otel.Tracer(...)` and `otel.GetTextMapPropagator()`. Only
`main` configures the provider with `obs.SetupTracing`, and flushes buffered
spans on shutdown via `tp.Shutdown`.

---

### Testing gRPC without ports, and shutting servers down

`acquirer_test.go`, `risk/grpc_test.go` and `obs/grpc_test.go` use
`google.golang.org/grpc/test/bufconn`: an in-memory `net.Listener` paired with
`grpc.WithContextDialer`. Tests run the full HTTP/2 framing, protobuf
marshaling, interceptors, metadata and timeouts without binding ephemeral TCP
ports or flaking in parallel runs.

On the server side (`cmd/sim/main.go`), shutdown runs in three steps:

1. `hs.Shutdown()` flips the standard `grpc.health.v1` service to
   `NOT_SERVING`.
2. `srv.GracefulStop()` stops accepting new connections and waits for
   in-flight RPCs to finish.
3. A 5-second timer falls back to `srv.Stop()` so a wedged RPC can't hang
   shutdown forever.

---

---

## S2 · Build {#s2-build}

20 minutes.

You synced the tests for this stretch on [Day 25](day-25.md#s2-build). If Day 26 isn't green yet, finish it first.

### gRPC risk checker, tracing and simulators {#s5-grpc-risk-checker-tracing-and-simulators}

Write `internal/risk/grpc.go` (`GRPC`) and `internal/obs/grpc.go`
(`SetupTracing`, `mdCarrier`, `ClientInterceptor`, `ServerInterceptor`). Then
run the full test suite and linter:

```sh
go test -race ./...
go mod tidy
golangci-lint run
```

Now run the five-process smoke test across terminals (or backgrounded jobs):

```sh
go run ./cmd/sim risk -addr 127.0.0.1:7101 &
go run ./cmd/sim risk -addr 127.0.0.1:7102 &
go run ./cmd/sim acquirer -name a1 -addr 127.0.0.1:7201 -control 127.0.0.1:7291 &
go run ./cmd/sim acquirer -name a2 -addr 127.0.0.1:7202 -control 127.0.0.1:7292 &
go run ./cmd/payd -risk-addrs 127.0.0.1:7101,127.0.0.1:7102 \
  -acquirers a1=127.0.0.1:7201,a2=127.0.0.1:7202 -trace
```

In another terminal, send one payment, break `a1`, and send six more:

```sh
KEY='Authorization: Bearer payd_sk_test_dev_m42'
curl -s -H "$KEY" -d '{"amount":10000,"currency":"JPY","source":"tok_ok"}' localhost:8080/v1/payments
curl -s -X POST 127.0.0.1:7291/failure-rate -d 1
for i in 1 2 3 4 5 6; do
  curl -s -H "$KEY" -d '{"amount":10000,"currency":"JPY","source":"tok_ok"}' localhost:8080/v1/payments
  echo
done
curl -s 127.0.0.1:7291/stats
curl -s 127.0.0.1:7292/stats
```

The first payment clears on `a1`. Once `a1`'s failure rate is 1, payments
fail over to `a2`, and `payd` logs `a1`'s breaker opening on the fifth
failure. The sixth payment skips `a1` completely. `a1` stops at 7 calls and
1 charge, and `a2` serves all 6 failover payments:

```text
{"time":"2026-11-29T14:39:59.084090338+05:30","level":"WARN","msg":"acquirer breaker","bank":"a1","from":"closed","to":"open"}
```

```json
{"calls":7,"charges":1}
{"calls":12,"charges":6}
```

Wait 10 seconds (`openFor`), reset `a1` with
`curl -X POST 127.0.0.1:7291/failure-rate -d 0`, and send another payment:
one half-open probe succeeds and `payd` logs `half-open` → `closed`. Stop
the background jobs when done.

**Stretch.** Add a `prometheus.GaugeVec` for breaker state per bank on
`obs.Metrics` and update it from `onChange`. Or add mTLS between `payd` and
`cmd/sim` using an ephemeral test CA (`crypto/x509` + `credentials.NewTLS`)
so no plaintext credentials stay on the wire.

??? example "Today's tests"

    === "breaker_test.go"

        ```go
        --8<-- "solutions/day27/internal/breaker/breaker_test.go"
        ```

    === "router_test.go"

        ```go
        --8<-- "solutions/day27/internal/acquirer/router_test.go"
        ```

    === "risk/grpc_test.go"

        ```go
        --8<-- "solutions/day27/internal/risk/grpc_test.go"
        ```

    === "obs/grpc_test.go"

        ```go
        --8<-- "solutions/day27/internal/obs/grpc_test.go"
        ```

??? tip "Hint 1: the atomic circuit breaker"
    Keep `epoch := time.Now()` so `b.now()` is `int64(time.Since(b.epoch))`.
    In `Allow`, `Open` checks `b.now()-b.openedAt.Load() < int64(b.openFor)`
    and races `b.transition(Open, HalfOpen)` plus `b.probing.Store(true)`.
    Losers call `tryProbe()` (`state == HalfOpen && probing.CompareAndSwap(false, true)`).
    In `Failure`, try `transition(HalfOpen, Open)` first (failed probe resets
    `openedAt` and clears `probing`), then `failures.Add(1) >= threshold && transition(Closed, Open)`.

??? tip "Hint 2: client error classification"
    In `acquirer.Client.classify`, switch on `status.Code(err)`: `Unavailable`
    wraps `payment.ErrAcquirerUnavailable` and `err`. `DeadlineExceeded`,
    `Canceled`, `Unknown` and `Internal` wrap `ErrOutcomeUnknown` and `err`.
    Everything else wraps only `err`. Two `%w` verbs let `errors.Is` match our
    sentinel while `status.Code` still finds the gRPC status underneath.

??? tip "Hint 3: router failover vs same-bank retry"
    In `route`, if `pinned` is set, filter `r.Banks` to that bank alone. Loop
    over `banks` calling `tryBank`: nil returns nil. `errors.Is(err, payment.ErrAcquirerUnavailable)`
    continues to the next bank. Anything else (`ErrOutcomeUnknown` or a
    caller error) returns immediately. Inside `tryBank`, only `ErrOutcomeUnknown`
    continues the retry loop (with `Backoff` and `ctx.Err()` check). Caller
    errors call `b.Breaker.Success()` and return at once.

??? tip "Hint 4: metadata carrier and deadline injection"
    `type mdCarrier metadata.MD` implements `Get`, `Set` and `Keys` for
    OpenTelemetry's `TextMapCarrier`. In `ClientInterceptor`, apply
    `context.WithTimeout(ctx, defaultTimeout)` when `_, ok := ctx.Deadline(); !ok`,
    start the client span, copy `metadata.FromOutgoingContext(ctx)` with
    `md.Copy()` before calling `Inject`, and attach it with
    `metadata.NewOutgoingContext`.

??? success "Reference solution"

    === "breaker.go"

        ```go
        --8<-- "solutions/day27/internal/breaker/breaker.go"
        ```

    === "client.go"

        ```go
        --8<-- "solutions/day27/internal/acquirer/client.go"
        ```

    === "router.go"

        ```go
        --8<-- "solutions/day27/internal/acquirer/router.go"
        ```

    === "risk/grpc.go"

        ```go
        --8<-- "solutions/day27/internal/risk/grpc.go"
        ```

    === "obs/grpc.go"

        ```go
        --8<-- "solutions/day27/internal/obs/grpc.go"
        ```

    === "problem.go"

        ```go
        --8<-- "solutions/day27/internal/httpapi/problem.go"
        ```

Commit when it's green:

```sh
git add -A && git commit -m "Day 25: gRPC risk and acquirer services, breakers, retries, OTel"
```

---

---

## S3 · Finish and explain {#s3-finish-and-explain}

20 minutes.

Finish today's build step until its tests pass. Then answer the question out loud, as you would to a colleague or an interviewer. Take three or four minutes, then open the model answer to compare.

> Your service calls two external dependencies: a fraud risk scorer and a
> payment acquirer that authorizes cards. Why is it safe to hedge the risk
> call across replicas, and why must you never hedge (or blindly fail over)
> the card authorization?

??? note "Model answer"
    **What's being tested.** Whether you distinguish read-only idempotent
    calls from state-mutating calls that move money, and how that distinction
    governs hedging, retries, failover and timeouts.

    **Senior-level outline.**

    1. **Risk checks are read-only.** Calling two replicas with the same
       payload computes the same score twice and changes nothing. After a
       short hedge delay (around p95, say 50ms), sending a second request
       cuts tail latency. The first response wins and `context` cancellation
       aborts the loser. The only cost is extra CPU on the risk tier.
    2. **Authorizations mutate external state.** Two acquirers don't share an
       idempotency table, so hedging across `a1` and `a2` can charge the card
       twice. Even hedging two requests to the same bank wastes bank capacity
       and risks partial failure if the key wasn't already recorded.
    3. **Split failures into "never ran" vs "unknown outcome".** Only an error
       known to occur before leaving the client (connection refused, an open
       circuit breaker, or our simulator's `Unavailable` contract) is safe to
       fail over to `a2`.
    4. **Timeout = unknown outcome.** A `DeadlineExceeded` or mid-flight drop
       means `a1` may already have charged the card. Retry the **same** bank
       (`a1`) with the **same** `Idempotency-Key` using exponential backoff
       with full jitter, never `a2`. If retries exhaust, return `504` (`ErrOutcomeUnknown`)
       and pin `a1` when the client retries (Day 32).
    5. **Circuit breakers protect both sides.** A per-bank atomic breaker
       stops sending fresh traffic to a failing bank (`closed->open->half-open`),
       and caller errors (`InvalidArgument`) don't trip it.
    6. **Deadlines end to end.** A client interceptor guarantees every RPC
       carries a deadline (`grpc-timeout`), so retries and slow banks never
       exceed the caller's budget.

    **Follow-ups to expect.**

    - *"What if a retry storm hits a recovering bank?"* Exponential backoff
      with full jitter spreads retries out, the breaker limits traffic to
      one half-open probe per cooldown, and bounded `MaxAttempts` caps total
      amplification.
    - *"What if the client retries after your `504`?"* Store the chosen
      acquirer with the idempotency record before or on unknown outcome and
      pass `AuthRequest.Acquirer` on replay (Day 32) so the retry goes back
      to `a1`, not `a2`.
    - *"When does hedging hurt the risk service?"* When the tier is already
      overloaded. A small hedge delay near p95 keeps extra load low, and you
      disable hedging or trip a breaker if error rates climb.
    - *"Does `bufconn` test real serialization and deadlines?"* Yes: it uses
      the full gRPC HTTP/2 transport, protobuf codecs, interceptors and
      `grpc-timeout` propagation, just over an in-memory pipe instead of TCP.

    **C++ comparison worth saying.** In C++ you'd use `grpc::ClientContext`
    deadlines and explicit channel management. In Go the deadline and trace
    context travel inside `context.Context` across `errgroup`, interceptors
    and RPCs uniformly, and lock-free `sync/atomic` CAS transitions keep the
    breaker simple without worrying about `memory_order` tuning.

    **Where it comes up.** This is the core of the 5-minute scatter-gather
    [walkthrough](../interview/walkthrough.md) on the [interview checklist](../interview/index.md),
    and the primary resilience story for fintech and platform teams such as
    Money Forward, OneBullEx, Cybozu and LegalOn in
    [target companies](../interview/companies.md).

---

## Wrap-up

**Interview checklist items covered today:**

- the 5-minute scatter-gather walkthrough: bounded fan-out, hedging only on idempotent reads, a circuit breaker on atomics, keyed retries with jitter
- OpenTelemetry trace propagation across services.

See the [interview checklist](../interview/index.md).

**Further reading** (all free and official):

- [Protocol Buffers documentation](https://protobuf.dev/) and
  [Buf documentation](https://buf.build/docs/)
- [gRPC Go docs](https://grpc.io/docs/languages/go/), and the gRPC guides on
  [deadlines](https://grpc.io/docs/guides/deadlines/),
  [status codes](https://grpc.io/docs/guides/status-codes/) and
  [health checking](https://grpc.io/docs/guides/health-checking/)
- [`google.golang.org/grpc` package docs](https://pkg.go.dev/google.golang.org/grpc)
- [OpenTelemetry for Go](https://opentelemetry.io/docs/languages/go/)
- [AWS Builders' Library: Timeouts, retries, and backoff with jitter](https://aws.amazon.com/builders-library/timeouts-retries-and-backoff-with-jitter/)

**New rows for the [C++ → Go reference](../reference/index.md):**
`protoc` + `grpc::Service` → `buf` + `go tool protoc-gen-go` / `protoc-gen-go-grpc`
with embedded `Unimplemented*Server`. `grpc::Channel` → `*grpc.ClientConn` from
`grpc.NewClient`. `ClientContext::set_deadline` → `context.WithTimeout` (sent
as `grpc-timeout`). gRPC interceptors → `UnaryClientInterceptor` /
`UnaryServerInterceptor`.
