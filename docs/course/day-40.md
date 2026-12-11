# Day 40 · Ordered shutdown

Today `payd` learns to stop cleanly on `SIGTERM`, in an order that loses no
work. Stop taking requests, drain what's in flight, then close what they
depend on.

| | Session | What you do |
|---|---|---|
| S1 | [Learn](#s1-learn) | Ordered graceful shutdown. Don't let hard shutdown burn a retry attempt. `Context.WithoutCancel` and database shutdown ordering. Why `app.App.Serve` waits on `Broker.WaitDrained` before `Consumer.Close` |
| S2 | [Build](#s2-build) | `internal/app` ordered shutdown |
| S3 | [Finish and explain](#s3-finish-and-explain) | Get today's tests green, then answer one question out loud |

**By the end of today**:

- `go test -race ./...` is green.
- Per-merchant concurrency caps isolate stalled merchant endpoints, so they don't block healthy merchants.
- `sim webhook-sink` verifies HMAC timestamps in constant time.
- Cancelling `payd` drains active HTTP payments, outbox rows, broker consumers and in-flight webhook deliveries in dependency order, before it closes pools.

---

## S1 · Learn {#s1-learn}

20 minutes. Read, and run the snippets that look surprising.

### Ordered graceful shutdown

<div class="illo" data-illo="shutdown"></div>

Shut down from the front door inward. Stop new traffic first and close the
databases last, so no component stops while another can still give it work.

??? info "What's happening"
    Killing processes abruptly drops HTTP responses, abandons outbox rows until the
    next restart poll, and leaves webhook rows leased until `lease_until` expires.
    `internal/app` shuts components down in strict upstream-to-downstream order:

    ```text
      SIGTERM / SIGINT
        1. ready.Store(false)     ──► /readyz flips to 503; wait ReadinessGrace (LB drains)
        2. api.Shutdown           ──► finish active HTTP requests (commits last payments + outbox)
        3. grpc.GracefulStop      ──► drain internal RPCs (hard Stop if deadline expires)
        4. relay.DrainOnce        ──► flush last committed outbox rows into broker
           broker.WaitDrained     ──► let Enqueuer Ack every broker message into webhook_deliveries
           consumer.Close         ──► stop Enqueuer cleanly
           dispatcher.Close       ──► finish active HTTP webhook deliveries & MarkDelivered
        5. admin.Shutdown         ──► close /metrics, /readyz, /livez
        6. broker.Close + pools   ──► close DB/Redis/gRPC client connections last
    ```

---

### Don't let hard shutdown burn a retry attempt

When `Dispatcher.Close(shutdownCtx)` hits `shutdownCtx.Done()` (say a merchant
endpoint hangs past `ShutdownTimeout`), `workpool.Pool.Close` cancels the worker
context (`ctx`), aborting `client.Do(req)`. If `deliver` treated `ctx.Err() !=
nil` as an endpoint failure, a pod restart would count against `MaxAttempts` and
push valid deliveries into backoff or DLQ.

Look closely at the distinction inside `Dispatcher.deliver`:

- `reqCtx` times out (`ctx.Err() == nil`): the *merchant* was slow. Count an
  attempt and call `ScheduleRetry` or `DeadLetter`.
- `ctx.Err() != nil` (parent worker context canceled by hard shutdown): `payd`
  is shutting down. Call `ReleaseLease(context.Background(), del.ID)` so the
  replacement pod picks it up right away with `Attempts` untouched.
- Conversely, if `client.Do` ALREADY returned `200 OK` right around the deadline,
  `MarkDelivered` runs with `context.WithoutCancel(ctx)` and a 2s timeout so we
  don't re-deliver an already acknowledged webhook after restart.

### `Context.WithoutCancel` and database shutdown ordering

Closing Postgres pools *last* in `app.App.Serve` is not cosmetic. Workers
marking delivered webhooks via `context.WithoutCancel(ctx)` still need a live
`pgxpool.Pool` until `Dispatcher.Close` has returned and every worker goroutine
has exited. Moving `pool.Close()` ahead of `Dispatcher.Close` causes intermittent
`closed pool` errors under shutdown load.

### Why `app.App.Serve` waits on `Broker.WaitDrained` before `Consumer.Close`

During ordered shutdown, `Relay.DrainOnce` pushes any newly committed payment
events into the in-memory broker, and then `app.App.Serve` tears down the
consumer. Without `Broker.WaitDrained(shutdownCtx, group, topic)`, calling
`consumer.Close()` on the next line can abort `Enqueuer` before it polls the
messages `Relay.DrainOnce` just published. Waiting on `Broker.WaitDrained` (woken
by `Ack`) guarantees every flushed outbox event enters `webhook_deliveries`
before `Enqueuer` exits.

---

## S2 · Build {#s2-build}

20 minutes.

You synced the tests for this stretch on [Day 38](day-38.md#s2-build). If Day 39 isn't green yet, finish it first.

### `internal/app` ordered shutdown {#s5-internal-app-ordered-shutdown}

Implement `WaitDrained` on `internal/broker` and `internal/app/app.go`, then run
all unit tests, race checks, and integration compile checks:

```sh
go test -race -count=1 ./...
go test -tags=integration -c ./internal/pgstore ./migrations ./internal/merchant
```

??? example "Today's tests"

    === "webhook/dispatcher_test.go"

        ```go
        --8<-- "solutions/day40/internal/webhook/dispatcher_test.go"
        ```

    === "app/app_test.go"

        ```go
        --8<-- "solutions/day40/internal/app/app_test.go"
        ```

    === "storetest/outbox.go"

        ```go
        --8<-- "solutions/day40/internal/storetest/outbox.go"
        ```

??? tip "Hint 1: Postgres Claim query with custom clock"
    Use `WITH due AS (SELECT id FROM webhook_deliveries WHERE status = 'pending'
    AND next_attempt_at <= $1 AND (lease_until IS NULL OR lease_until <= $1)
    ORDER BY next_attempt_at, created_at, id LIMIT $3 FOR UPDATE SKIP LOCKED)
    UPDATE webhook_deliveries wd SET lease_until = $2 FROM due WHERE wd.id =
    due.id RETURNING ...` inside `InTx`. Passing `$1 = now()` and `$2 =
    now.Add(leaseFor)` lets `storetest.WebhooksDispatch` test lease expiry and
    retries deterministically without sleeping.

??? tip "Hint 2: non-blocking per-merchant bulkhead"
    Don't block worker goroutines waiting on another tenant's semaphore slot
    inside `workpool`. Instead, call `tryAcquireMerchant(d.MerchantID)` in
    `DispatchOnce`. If that merchant is at `MaxPerMerchant`, call
    `ReleaseLease` on the extra rows and continue submitting later rows in the
    batch for other merchants. Release the merchant slot and call `d.Notify()`
    when `deliver` returns.

??? tip "Hint 3: deterministic listener binding in app.New"
    Bind `net.Listen` inside `app.New` before `Serve` runs so callers passing
    `:0` can read `APIAddr()`, `AdminAddr()`, and `GRPCAddr()` immediately
    without polling or racing goroutines.

??? tip "Hint 4: preserving acks across hard shutdown"
    Pass `attemptCtx` derived from the worker's cancellable `ctx` into HTTP
    requests so `Close(shutdownCtx)` cancels hung targets at deadline. Once a
    request returns `2xx`, use `context.WithoutCancel(ctx)` with a 2s timeout
    for `MarkDelivered` so an acknowledged delivery is never re-sent on restart.

??? success "Reference solution"

    === "webhook/sign.go"

        ```go
        --8<-- "solutions/day40/internal/webhook/sign.go"
        ```

    === "webhook/webhook.go"

        ```go
        --8<-- "solutions/day40/internal/webhook/webhook.go"
        ```

    === "webhook/dispatcher.go"

        ```go
        --8<-- "solutions/day40/internal/webhook/dispatcher.go"
        ```

    === "pgstore/webhooks.go"

        ```go
        --8<-- "solutions/day40/internal/pgstore/webhooks.go"
        ```

    === "sim/webhook.go"

        ```go
        --8<-- "solutions/day40/internal/sim/webhook.go"
        ```

    === "app/app.go"

        ```go
        --8<-- "solutions/day40/internal/app/app.go"
        ```

    === "cmd/payd/main.go"

        ```go
        --8<-- "solutions/day40/cmd/payd/main.go"
        ```

Commit when it's green:

```sh
git add -A && git commit -m "Day 38: leased webhook dispatcher, HMAC signing, ordered shutdown"
```

---

---

## S3 · Finish and explain {#s3-finish-and-explain}

20 minutes.

Finish today's build step until its tests pass. Then answer the question out loud, as you would to a colleague or an interviewer. Take three or four minutes, then open the model answer to compare.

> Kubernetes (or an operator) sends `SIGTERM` to a `payd` replica. One
> webhook delivery is mid-POST, and a public payment request is in flight.
> Walk through everything that happens.

??? note "Model answer"
    **What's being tested.** Whether you think of shutdown as a dependency
    graph rather than calling `os.Exit` or canceling one shared root `ctx`
    everywhere at once.

    **Senior-level outline.**

    1. **Flip readiness off first, wait a grace window.** `ready.Store(false)`
       immediately switches `/readyz` to `503`. Waiting `ReadinessGrace` lets
       the load balancer / kube-proxy endpoints update stop sending *new*
       traffic before closing the public socket (in Kubernetes, `SIGTERM` and
       endpoint removal race asynchronously).
    2. **Drain incoming RPCs while dependencies stay open.** `api.Shutdown`
       closes the listener against new connections and waits for active HTTP
       requests (such as the in-flight `POST /v1/payments`) to authorize,
       commit `(payments, ledger, outbox)`, and return `201`. Only then does
       `grpc.GracefulStop` stop any internal gRPC server. Note we do *not*
       cancel the Postgres pool or outbox relay before HTTP finishes.
    3. **Flush pipeline downstream without dropping committed events.**
       Run one final `Relay.DrainOnce` for payments committed during HTTP
       drain, wait for `Broker.WaitDrained` so `Enqueuer` inserts and `Ack`s
       into `webhook_deliveries`, then close the consumer and stop the
       dispatcher claim loop.
    4. **Drain in-flight deliveries, handle hard deadline cleanly.**
       `Dispatcher.Close(shutdownCtx)` stops intake (`workpool.Close`) and
       waits for the active `POST` to finish:
       - If the merchant responds `200` within budget, `MarkDelivered` runs
         via `context.WithoutCancel` before the DB pool closes, so the next
         pod won't double-deliver.
       - If the target hangs past `ShutdownTimeout`, `workpool.Close` cancels
         the worker context, aborting the TCP socket. `deliver` detects
         `ctx.Err() != nil` and calls `ReleaseLease` so the next replica picks
         up cleanly without wasting an attempt (or at worst `lease_until`
         expires if the pod receives `SIGKILL`).
    5. **Tear down admin and pools last.** `admin.Shutdown`, `Broker.Close`,
       gRPC client connections, Redis, and `pgxpool.Pool.Close()` happen only
       after every worker goroutine has exited.

    **Follow-ups to expect.**

    - *"Why not use a single root `ctx` from `signal.NotifyContext` for HTTP handlers, SQL queries, and background workers?"*
      If you pass the signal `ctx` directly to in-flight HTTP handlers or
      `Dispatcher` workers, `SIGTERM` instantly aborts live SQL commits and
      HTTP responses on millisecond 0 instead of draining them. Keep separate
      drain contexts with explicit shutdown budgets.
    - *"What if Kubernetes sends `SIGKILL` before `ShutdownTimeout`?"*
      Set `terminationGracePeriodSeconds` slightly above `ReadinessGrace +
      ShutdownTimeout`. Even on `SIGKILL`, idempotency keys, Postgres
      transactions, outbox rows, and `lease_until` expiry leave zero corrupt
      state.
    - *"What if the merchant received the webhook just as `payd` timed out?"*
      Webhooks are at-least-once by contract. Merchants must deduplicate on
      `Payd-Event-Id` (`webhook_deliveries` and our own `sim.WebhookSink`
      expose `Payd-Event-Id` for that reason).

    **C++ comparison worth saying.** Canceling one global `stop_source` on
    `SIGTERM` in C++ is like pulling the rug out from under running threads:
    database writes abort mid-flight. Ordered shutdown flips intake readiness off
    first, joins upstream producers (`HTTP` -> `Outbox` -> `Broker`), drains
    bounded worker pools with a hard deadline (`stop_token`), and destroys
    shared pools (`pgxpool`, Redis) only after every thread has joined.

    **Where it comes up.** Production readiness and Go backend systems rounds
    (Mercari, PayPay, Tier-4/fintech backends) and the graceful shutdown item on
    the [interview checklist](../interview/index.md). See also the
    [5-minute walkthrough](../interview/walkthrough.md#415-operations).

---

## Wrap-up

**Interview checklist items covered today:** outbound webhook dispatch with
leases and dead-letter queues, per-merchant bulkheads, constant-time HMAC
signing with replay tolerance, and ordered graceful shutdown. See the
[interview checklist](../interview/index.md).

**Further reading** (all free and official):

- [Go standard library: `crypto/hmac`](https://pkg.go.dev/crypto/hmac) and
  [`crypto/subtle`](https://pkg.go.dev/crypto/subtle)
- [Go standard library: `net/http.Server.Shutdown`](https://pkg.go.dev/net/http#Server.Shutdown)
- [Kubernetes docs: Pod Lifecycle and Termination of Pods](https://kubernetes.io/docs/concepts/workloads/pods/pod-lifecycle/#pod-termination)
- [AWS Builders' Library: Timeouts, retries, and backoff with jitter](https://aws.amazon.com/builders-library/timeouts-retries-and-backoff-with-jitter/)

**New rows for the [C++ → Go reference](../reference/index.md):**
webhook payload signing → `crypto/hmac` + `hmac.Equal` with `t=...,v1=...`.
Per-tenant bulkhead → bounded `workpool.Pool` + per-merchant active cap.
Ordered daemon teardown → readiness flip, `http.Server.Shutdown`,
`grpc.GracefulStop`, worker drain, resource `Close`.
