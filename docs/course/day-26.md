# Day 26 · Retries and interceptors

Today `payd` talks gRPC to simulated banks through a router that retries with backoff and respects the breaker. Interceptors are gRPC's middleware.

| | Session | What you do |
|---|---|---|
| S1 | [Learn](#s1-learn) | Interceptors. Retries, backoff and full jitter. Why Authorize is never hedged. Copying outgoing gRPC metadata |
| S2 | [Build](#s2-build) | Acquirer client and router |
| S3 | [Finish and explain](#s3-finish-and-explain) | Get today's tests green, then answer one question out loud |

**By the end of today** the acquirer client and router are green, and you can explain exponential backoff with full jitter.

---

## S1 · Learn {#s1-learn}

20 minutes. Read, and run the snippets that look surprising.

### Interceptors

A unary interceptor is gRPC's handler middleware:

```go
type UnaryClientInterceptor func(
    ctx context.Context, method string, req, reply any,
    cc *grpc.ClientConn, invoker grpc.UnaryInvoker, opts ...grpc.CallOption,
) error

type UnaryServerInterceptor func(
    ctx context.Context, req any,
    info *grpc.UnaryServerInfo, handler grpc.UnaryHandler,
) (any, error)
```

`obs.ClientInterceptor` does five things for every outgoing RPC:

1. It makes sure the RPC has a deadline, with a 2s default if the caller forgot one.
2. It opens a client span.
3. It injects W3C `traceparent` into the outgoing gRPC `metadata.MD`.
4. It calls `invoker`.
5. It records the gRPC status code on the span.

`obs.ServerInterceptor` extracts that trace context from incoming metadata
so client and server spans share one `TraceID`.

Unlike `net/http`, `grpc.NewServer()` does **not** recover panics in RPC
handlers by default. A panicking RPC crashes the whole server process unless
you add a recovery interceptor.

### Retries, backoff and full jitter

<div class="illo" data-illo="jitter"></div>

Retrying at once turns a blip into a stampede. Exponential backoff spaces the
retries out. Full jitter randomizes them so clients stop arriving together.

??? info "What's happening"
    Retrying immediately on failure turns a blip into a thundering herd: every
    client retries at the same instant. Exponential backoff widens the wait as
    $base \cdot 2^{\text{attempt}}$ capped at `maxWait`, and **full jitter** picks
    a uniform random duration in $[0, \text{ceiling})$:

    ```go
    ceiling := maxWait
    if attempt < 62 && base<<attempt > 0 && base<<attempt < maxWait {
        ceiling = base << attempt
    }
    return time.Duration(rnd() * float64(ceiling))
    ```

    A retry budget matters too: `Router` caps retries at `MaxAttempts` (3 in
    `cmd/payd`) and stops at once when the caller's `ctx.Err()` is non-nil.

!!! example "Try it: full jitter and two %w verbs"
    Seeded so the sleeps are the same every run. Change the seed to see
    the spread. Press **Run**, or **Edit** to change it first.

    ```go title="examples/tryit/day09-backoff/main.go"
    --8<-- "examples/tryit/day09-backoff/main.go"
    ```

### Why Authorize is never hedged

On Day 16 you wrote `risk.Hedged`. It sends the check to replica A and waits
50ms. If A hasn't answered, it sends the check to replica B too, and takes
the first answer. Risk checks have no side effects: a duplicate check wastes
CPU, nothing else.

Hedging an `Authorize` call is a double charge waiting to happen. Bank `a1`
and bank `a2` do not share an idempotency store. Sending `Authorize` to both
at once can approve and settle the card on both banks while your service
throws away the slower response. Even hedging two attempts to the **same**
bank with the same key doubles load on the bank for every slow request.

The asymmetry is the rule for today's drill:

- **Idempotent reads** (`RiskService.Check`): hedge across replicas, bound
  with a deadline, cancel losers via `ctx`.
- **Non-idempotent or side-effecting writes** (`AcquirerService.Authorize`,
  `Capture`, `Void`, `Refund`): never hedge. Only retry with the **same**
  `IdempotencyKey` to the **same** bank when the outcome is unknown.

### Copying outgoing gRPC metadata

```go
md, _ := metadata.FromOutgoingContext(ctx)
md = md.Copy()
otel.GetTextMapPropagator().Inject(ctx, mdCarrier(md))
ctx = metadata.NewOutgoingContext(ctx, md)
```

`metadata.FromOutgoingContext` returns the internal map backing the context
value. Mutating it without `md.Copy()` is a data race whenever concurrent
goroutines derive requests from the same parent `ctx`. `NewOutgoingContext`
replaces the map on a child context instead.

---

## S2 · Build {#s2-build}

20 minutes.

You synced the tests for this stretch on [Day 25](day-25.md#s2-build). If Day 25 isn't green yet, finish it first.

### Acquirer client and router {#s4-acquirer-client-and-router}

Write `internal/acquirer/client.go` (wrapping `acquirerv1.AcquirerServiceClient`
and `classify`) and `internal/acquirer/router.go` (`Router`, `tryBank`,
`attempt`, `Backoff` and context-aware `sleep`).

```sh
go test -race ./internal/acquirer
```

---

## S3 · Finish and explain {#s3-finish-and-explain}

20 minutes.

Finish today's build step until its tests pass. Then answer the question out loud, as you would to a colleague or an interviewer. Take three or four minutes, then open the model answer to compare.

> Why add jitter to exponential backoff, and what is "full jitter"?

??? note "Model answer"
    1. **Without jitter, clients retry in lockstep:** everyone who failed at once retries at once, causing another spike.
    2. **Full jitter** waits a random time between 0 and the exponential cap (`rand(0, min(cap, base·2^n))`), spreading retries out.
    3. **Bound it:** a maximum attempt count and a total deadline from the context, and retry only errors that are retryable and requests that are idempotent.
    4. **Never retry** a non-idempotent call such as a charge without an idempotency key (Day 32).

## Wrap-up

Next: [Day 27 · Tracing and testing gRPC](day-27.md), which carries on from here.
