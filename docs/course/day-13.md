# Day 13 · Webhooks and ordered shutdown

Yesterday your payment events landed cleanly in `webhook_deliveries` via the
transactional outbox and partitioned broker. Today you push them out across the
wire to merchants without letting one slow merchant endpoint stall the whole
fleet, and without tearing half a delivery or HTTP request in two when `payd`
receives `SIGTERM`.

| | Session | What you do |
|---|---|---|
| S1 | [Concepts](#s1-concepts) | Leased dispatch (`lease_until` + `SKIP LOCKED`), per-merchant bulkheads, HMAC `t=...,v1=...` signing, exponential backoff + DLQ, ordered shutdown |
| S2 | [Internals and gotchas](#s2-internals-and-gotchas) | Yielding leases on bulkhead overflow, hard-stop lease release vs retry count, `httptest.Server.Close` trap, draining broker before consumer close |
| S3 | [Build: leases, HMAC signing, and dispatcher](#s3-leases-hmac-signing-and-dispatcher) | `webhook.Sign` / `Verify`, `pgstore.Webhooks` (`Claim`/`Retry`/`DeadLetter`/`Replay`), `webhook.Dispatcher` + `workpool` bulkhead |
| S4 | [Build: `sim webhook-sink` and smoke test](#s4-sim-webhook-sink-and-smoke-test) | `sim.WebhookSink`, `cmd/sim webhook-sink`, end-to-end signed webhook delivery |
| S5 | [Build: `internal/app` ordered shutdown](#s5-internal-app-ordered-shutdown) | `app.App`, readiness flip, HTTP `Shutdown`, gRPC `GracefulStop`, pipeline drain, `cmd/payd` wiring |
| S6 | [Drill](#s6-drill) | `SIGTERM` in the middle of a delivery |

**By the end of today** `go test -race ./...` is green, stalled merchant endpoints
isolate behind per-merchant concurrency caps instead of blocking healthy
merchants, `sim webhook-sink` verifies HMAC timestamps in constant time, and
cancelling `payd` drains active HTTP payments, outbox rows, broker consumers,
and in-flight webhook deliveries in dependency order before closing pools.

| C++ you know | Go you'll use today |
|---|---|
| `std::jthread` pool + per-key semaphore | `workpool.Pool[webhook.Delivery]` + per-merchant active count bulkhead |
| `OpenSSL` HMAC-SHA256 + `CRYPTO_memcmp` | `crypto/hmac` + `crypto/sha256` (`hmac.Equal` constant-time check) |
| Ordered teardown RAII stack | `app.App.Serve`: readiness flip, `http.Server.Shutdown`, `grpc.GracefulStop`, worker drain, resource `Close` |
| Lease lock with expiry timestamp | Postgres `UPDATE ... FOR UPDATE SKIP LOCKED` setting `lease_until` |

---

## S1 · Concepts {#s1-concepts}

20 minutes. Read, and trace each failure mode.

### Why leases beat holding a transaction open over HTTP

On Day 12 `Outbox.Drain` kept a Postgres transaction open while publishing to
the in-memory broker. That is fast (microseconds) in memory. Sending webhooks
to arbitrary merchant servers over the public internet can take seconds per
attempt. Holding a database connection and `FOR UPDATE` row lock across external
HTTP calls exhausts `MaxConns` immediately.

Instead, `Claim` uses a short transaction with `FOR UPDATE SKIP LOCKED` to stamp
`lease_until = now + leaseFor` and returns immediately:

```text
  Claim tx (microseconds)          Worker pool (seconds)             Complete tx (microseconds)
  ────────────────────────         ─────────────────────             ──────────────────────────
  SELECT ... FOR UPDATE            HTTP POST merchant URL            MarkDelivered (status='delivered')
  SKIP LOCKED                      Payd-Event-Id + Payd-Signature    OR ScheduleRetry (attempts+1, backoff)
  SET lease_until = now+30s  ──►   (no DB connection held)      ──►  OR DeadLetter (status='dead_letter')
  COMMIT
```

If a worker crashes mid-POST, nothing lingers locked in Postgres: once `now`
passes `lease_until`, another replica claims the row cleanly.

### Per-merchant bulkhead and head-of-line blocking

A single broken merchant webhook taking 5s per timeout must not starve every
other merchant sharing the worker pool. `Dispatcher` tracks `active[merchantID]`
capped at `MaxPerMerchant` (default `2`) in front of `Workers` (`8`):

```text
  Claimed batch: [m_slow x6, m_fast x2]
    ├─► m_slow #1, #2  ──► workpool workers (active["m_slow"] = 2 == limit)
    ├─► m_slow #3..#6  ──► ReleaseLease immediately (other merchants aren't blocked behind them)
    └─► m_fast #1, #2  ──► workpool workers finish in milliseconds, call Notify() when slots free
```

Yielding overflow leases immediately without bumping `attempts` avoids burning
retry budget when a merchant simply has a burst of events, and frees pool
threads for other tenants.

### HMAC signatures and replay protection

<div class="illo" data-illo="hmac"></div>

Each webhook carries an HMAC of its timestamp and raw body. One signature
proves the body is untouched and the request is recent.

??? info "What's happening"
    Every webhook carries two headers (matching [the API spec](../capstone/api.md#webhooks)):

    ```http
    Payd-Event-Id: evt_01936f3a-7d1c-7e0b-8b9a-5e2f0c4d1a22
    Payd-Signature: t=1764581400,v1=5b1f...e9
    ```

    `Sign` computes `HMAC-SHA256(secret, "{t}.{raw_body}")`. Signing the unix
    timestamp `t` together with the raw payload stops two attacks:

    - Tampering with the body breaks `v1`.
    - Capturing a valid request and replaying it hours later fails the clock skew
      check (`|now - t| <= 5m`) in `Verify`. Bumping `t` without knowing the secret
      breaks `v1`.
    - Comparing digests uses `hmac.Equal` (which wraps `crypto/subtle.ConstantTimeCompare`),
      matching Day 6 API-key comparison.

!!! example "Try it: sign and verify a webhook"
    The `t=...,v1=...` scheme against tampering, replay and a wrong key.
    Press **Run**, or **Edit** to change it first.

    ```go title="examples/tryit/day13-hmac/main.go"
    --8<-- "examples/tryit/day13-hmac/main.go"
    ```

### Exponential backoff with full jitter, then DLQ

When delivery returns non-2xx or hits a transport error:

- If `attempts + 1 < MaxAttempts` (default `5`), compute
  `delay = rand.N(min(MaxBackoff, BaseBackoff * 2^attempt) + 1)` (full jitter)
  and call `ScheduleRetry` with `next_attempt_at = now + delay`.
- Otherwise call `DeadLetter` (`status = 'dead_letter'`), increment
  `payd_webhook_deliveries_total{outcome="dead_letter"}`, and stop retrying
  until an operator invokes `Replay(id)`.

### Ordered graceful shutdown

<div class="illo" data-illo="shutdown"></div>

Shut down from the front door inward: stop new traffic first, close the
databases last, so no component stops while another can still hand it work.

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

## S2 · Internals and gotchas {#s2-internals-and-gotchas}

20 minutes. Look closely at what happens on the boundaries.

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

### Gotcha while writing the tests: `httptest.Server.Close` waits for hung handlers

In `TestShutdownHardDeadlineStopsHungDispatcher`, a naive mock server handler
wrote `<-r.Context().Done()`. When `App.Serve` hit its 40ms deadline and
canceled the client, `defer srv.Close()` deadlocked because Go's
`httptest.Server.Close` waits on active handler goroutines (`wg.Wait()`) before
closing idle HTTP/1.1 handlers whose TCP FIN hasn't woken `ServeHTTP`. Selecting
on a test-owned `stopSrv` channel closed *before* `srv.Close()` lets `srv.Close()`
return while still proving `App.Serve` exited at 40ms without waiting for the
endpoint.

---

## S3–S5 · Build {#s3-s5-build}

About 60 minutes: one session per step below.

### Start

```sh
cd ~/code/payd
"$COURSE/scripts/sync-tests.sh" 13 . internal/storetest cmd/payd
go test ./...   # obs, broker, webhook, sim, pgstore, app need today's code
```

Remember to check `internal/storetest` (adds `storetest.WebhooksDispatch`) and
`cmd/payd/main.go` (adds webhook dispatcher flags, `metrics.Webhooks`, and
`app.New`/`Serve`). Add `Metrics.Webhooks` (`payd_webhook_deliveries_total`) to
`internal/obs`, and `Consumer.Group()`, `Consumer.Topic()`, and
`Broker.WaitDrained(ctx, group, topic)` to `internal/broker`. If Day 12 isn't
finished, `"$COURSE/scripts/checkpoint.sh" 12 .` restores Day 12 cleanly.

### The API to implement

```go
// internal/obs (addition)
type Metrics struct {
    // ... existing fields ...
    Webhooks *prometheus.CounterVec // payd_webhook_deliveries_total{outcome}
}

// internal/broker (additions)
func (c *Consumer) Group() string
func (c *Consumer) Topic() string
func (b *Broker) WaitDrained(ctx context.Context, group, topic string) error

// internal/webhook
const (
    StatusPending    = "pending"
    StatusDelivered  = "delivered"
    StatusDeadLetter = "dead_letter"

    HeaderEventID    = "Payd-Event-Id"
    HeaderSignature  = "Payd-Signature"
    DefaultTolerance = 5 * time.Minute
)

var ErrNotFound, ErrInvalidSignature, ErrExpiredSignature error

func Sign(secret, payload []byte, ts time.Time) string
func Verify(header string, secret, payload []byte, now time.Time, tolerance time.Duration) error

type Delivery struct {
    // ... Day 12 fields plus:
    NextAttemptAt time.Time
    LeaseUntil    *time.Time
    LastError     string
    DeliveredAt   *time.Time
}

type Store interface {
    Enqueue(ctx context.Context, d Delivery) (inserted bool, err error)
    List(ctx context.Context, merchantID string) ([]Delivery, error)
    Claim(ctx context.Context, limit int, leaseFor time.Duration) ([]Delivery, error)
    ReleaseLease(ctx context.Context, id string) error
    MarkDelivered(ctx context.Context, id string) error
    ScheduleRetry(ctx context.Context, id string, nextAt time.Time, lastErr string) error
    DeadLetter(ctx context.Context, id, lastErr string) error
    Replay(ctx context.Context, id string) error
}

type Enqueuer struct {
    Store      Store
    OnEnqueued func() // wakes Dispatcher on insert
    Logger     *slog.Logger
}

type DispatcherConfig struct { /* Store, Merchants, Client, Workers, MaxPerMerchant, MaxAttempts, LeaseDuration, PollInterval, RequestTimeout, BaseBackoff, MaxBackoff, Backoff, Now, Logger, OnOutcome */ }
func NewDispatcher(cfg DispatcherConfig) *Dispatcher
func (d *Dispatcher) Notify()
func (d *Dispatcher) DispatchOnce(ctx context.Context) (int, error)
func (d *Dispatcher) Run(ctx context.Context) error
func (d *Dispatcher) Close(ctx context.Context) error

// internal/pgstore (updated constructor)
func NewWebhooks(pool *pgxpool.Pool, now ...func() time.Time) *Webhooks

// internal/sim
type WebhookSink struct{ /* ... */ }
func NewWebhookSink(secret []byte, now ...func() time.Time) *WebhookSink
func (s *WebhookSink) Handler() http.Handler // POST /webhooks/payd, GET /stats, GET /events

// internal/app
const DefaultShutdownTimeout = 15 * time.Second
type Config struct {
    Ready *atomic.Bool; API, Admin *http.Server; GRPC *grpc.Server; GRPCAddr string
    Relay *outbox.Relay; Consumer *broker.Consumer; Enqueuer *webhook.Enqueuer
    Dispatcher *webhook.Dispatcher; Broker *broker.Broker; Closers []io.Closer
    ReadinessGrace, ShutdownTimeout time.Duration; Logger *slog.Logger
    OnStep func(step string)
}
func New(cfg Config) (*App, error)
func (a *App) APIAddr() net.Addr
func (a *App) AdminAddr() net.Addr
func (a *App) GRPCAddr() net.Addr
func (a *App) Serve(ctx context.Context) error
```

Rules the tests check:

- **`storetest.WebhooksDispatch`** (against `webhook.MemStore` and
  `pgstore.Webhooks`). `Claim` stamps `lease_until`; a second `Claim` before
  expiry returns 0 rows; advancing past `lease_until` reclaims the row.
  `ReleaseLease` clears the lease without incrementing `Attempts`.
  `ScheduleRetry` bumps `Attempts`, saves `LastError`, and hides the row until
  `next_attempt_at`. `DeadLetter` excludes the row from `Claim`; `Replay`
  resets status to `pending` and `Attempts = 0`. Four concurrent claimers on 12
  rows claim each row once.
- **`webhook` signing & dispatcher.** `Sign`/`Verify` verify valid timestamps,
  reject wrong secret or tampered body with `ErrInvalidSignature`, and reject
  stale timestamps with `ErrExpiredSignature`. Failed deliveries retry and
  dead-letter after `MaxAttempts`, then deliver after `Replay`. With `Workers =
  4` and `MaxPerMerchant = 2`, 6 blocked deliveries for `m_slow` do not stop 2
  deliveries for `m_fast` from finishing.
- **`app` ordered shutdown.** Shutting down during an active payment request
  records steps in exact order (`readiness_false` -> `http_shutdown` ->
  `grpc_graceful_stop` -> `drain_workers` -> `admin_shutdown` ->
  `close_resources`), completes the HTTP response (`201`), delivers both
  `payment.authorized` and `payment.captured` webhooks with valid HMAC
  signatures, marks them `delivered`, and closes all resources with zero
  leaked goroutines (`goleak`). Under a short `ShutdownTimeout`, a hung
  webhook target is canceled cleanly at deadline.

### S3 · Leases, HMAC signing, and dispatcher {#s3-leases-hmac-signing-and-dispatcher}

Implement `internal/webhook/sign.go`, extend `webhook.Store` / `MemStore` and
`pgstore.Webhooks`, add `Dispatcher` using `internal/workpool`, and add
`Webhooks` metrics to `internal/obs`.

```sh
go test -race -v ./internal/webhook ./internal/obs
```

### S4 · `sim webhook-sink` and smoke test {#s4-sim-webhook-sink-and-smoke-test}

Add `internal/sim/webhook.go` and the `webhook-sink` subcommand to `cmd/sim`.
Run `sim webhook-sink` alongside `payd` in two terminals and trigger a payment:

```sh
# terminal 1
go run ./cmd/sim webhook-sink -addr 127.0.0.1:9900 -secret whsec_dev

# terminal 2
go run ./cmd/payd
curl -s -H 'Authorization: Bearer payd_sk_test_dev_m42' \
  -H 'Idempotency-Key: wh_smoke_1' \
  -d '{"amount":2500,"currency":"USD","source":"tok_ok"}' \
  http://127.0.0.1:8080/v1/payments
curl -s http://127.0.0.1:9900/events
```

### S5 · `internal/app` ordered shutdown {#s5-internal-app-ordered-shutdown}

Implement `WaitDrained` on `internal/broker` and `internal/app/app.go`, then run
all unit tests, race checks, and integration compile checks:

```sh
go test -race -count=1 ./...
go test -tags=integration -c ./internal/pgstore ./migrations ./internal/merchant
```

??? example "Today's tests"

    === "webhook/dispatcher_test.go"

        ```go
        --8<-- "solutions/day13/internal/webhook/dispatcher_test.go"
        ```

    === "app/app_test.go"

        ```go
        --8<-- "solutions/day13/internal/app/app_test.go"
        ```

    === "storetest/outbox.go"

        ```go
        --8<-- "solutions/day13/internal/storetest/outbox.go"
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
    `DispatchOnce`; if that merchant is at `MaxPerMerchant`, call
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
        --8<-- "solutions/day13/internal/webhook/sign.go"
        ```

    === "webhook/webhook.go"

        ```go
        --8<-- "solutions/day13/internal/webhook/webhook.go"
        ```

    === "webhook/dispatcher.go"

        ```go
        --8<-- "solutions/day13/internal/webhook/dispatcher.go"
        ```

    === "pgstore/webhooks.go"

        ```go
        --8<-- "solutions/day13/internal/pgstore/webhooks.go"
        ```

    === "sim/webhook.go"

        ```go
        --8<-- "solutions/day13/internal/sim/webhook.go"
        ```

    === "app/app.go"

        ```go
        --8<-- "solutions/day13/internal/app/app.go"
        ```

    === "cmd/payd/main.go"

        ```go
        --8<-- "solutions/day13/cmd/payd/main.go"
        ```

Commit when it's green:

```sh
git add -A && git commit -m "Day 13: leased webhook dispatcher, HMAC signing, ordered shutdown"
```

---

## S6 · Drill {#s6-drill}

20 minutes. Set the timer, answer out loud as if to an interviewer (aim
for 3–4 minutes), then open the model answer and compare.

> Walk through everything that happens when Kubernetes (or an operator) sends
> `SIGTERM` to a `payd` replica while one webhook delivery is mid-POST and a
> public payment request is in flight.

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
         the worker context, aborting the TCP socket; `deliver` detects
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
      Webhooks are at-least-once by contract; merchants must deduplicate on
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
    the [interview checklist](../interview/index.md); see also the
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
webhook payload signing → `crypto/hmac` + `hmac.Equal` with `t=...,v1=...`;
per-tenant bulkhead → bounded `workpool.Pool` + per-merchant active cap;
ordered daemon teardown → readiness flip, `http.Server.Shutdown`,
`grpc.GracefulStop`, worker drain, resource `Close`.
