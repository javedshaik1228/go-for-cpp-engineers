# Day 38 · Leases and signed webhooks

Yesterday your payment events landed cleanly in `webhook_deliveries` via the
transactional outbox and partitioned broker. Today you send them over the
wire to merchants. One slow merchant endpoint must not stall the whole
fleet. And a delivery or HTTP request must not tear in two when `payd`
receives `SIGTERM`.

| | Session | What you do |
|---|---|---|
| S1 | [Learn](#s1-learn) | Why leases beat holding a transaction open over HTTP. HMAC signatures and replay protection |
| S2 | [Build](#s2-build) | Leases, HMAC signing, and dispatcher |
| S3 | [Finish and explain](#s3-finish-and-explain) | Get today's tests green, then answer one question out loud |

**By the end of today** webhook deliveries are leased and signed, and you can explain how HMAC signatures and timestamps stop replays.

| C++ you know | Go you'll use today |
|---|---|
| `std::jthread` pool + per-key semaphore | `workpool.Pool[webhook.Delivery]` + per-merchant active count bulkhead |
| `OpenSSL` HMAC-SHA256 + `CRYPTO_memcmp` | `crypto/hmac` + `crypto/sha256` (`hmac.Equal` constant-time check) |
| Ordered teardown RAII stack | `app.App.Serve`: readiness flip, `http.Server.Shutdown`, `grpc.GracefulStop`, worker drain, resource `Close` |
| Lease lock with expiry timestamp | Postgres `UPDATE ... FOR UPDATE SKIP LOCKED` setting `lease_until` |

---

## S1 · Learn {#s1-learn}

20 minutes. Read, and run the snippets that look surprising.

### Why leases beat holding a transaction open over HTTP

On Day 35 `Outbox.Drain` kept a Postgres transaction open while publishing to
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
      matching Day 16 API-key comparison.

!!! example "Try it: sign and verify a webhook"
    The `t=...,v1=...` scheme against tampering, replay and a wrong key.
    Press **Run**, or **Edit** to change it first.

    ```go title="examples/tryit/day13-hmac/main.go"
    --8<-- "examples/tryit/day13-hmac/main.go"
    ```

---

## S2 · Build {#s2-build}

20 minutes.

### Start

```sh
cd ~/code/payd
course sync 38 . internal/storetest cmd/payd
go test ./...   # obs, broker, webhook, sim, pgstore, app need today's code
```

Remember to check `internal/storetest` (adds `storetest.WebhooksDispatch`) and
`cmd/payd/main.go` (adds webhook dispatcher flags, `metrics.Webhooks`, and
`app.New`/`Serve`). Add `Metrics.Webhooks` (`payd_webhook_deliveries_total`) to
`internal/obs`, and `Consumer.Group()`, `Consumer.Topic()`, and
`Broker.WaitDrained(ctx, group, topic)` to `internal/broker`. If Day 37 isn't
finished, `course checkpoint 37 .` restores Day 37 cleanly.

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
    // ... Day 35 fields plus:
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
  `pgstore.Webhooks`). `Claim` stamps `lease_until`. A second `Claim` before
  expiry returns 0 rows. Advancing past `lease_until` reclaims the row.
  `ReleaseLease` clears the lease without incrementing `Attempts`.
  `ScheduleRetry` bumps `Attempts`, saves `LastError`, and hides the row until
  `next_attempt_at`. `DeadLetter` excludes the row from `Claim`. `Replay`
  resets status to `pending` and `Attempts = 0`. Four concurrent claimers on 12
  rows claim each row once.
- **`webhook` signing & dispatcher.** `Sign`/`Verify` verify valid timestamps,
  reject wrong secret or tampered body with `ErrInvalidSignature`, and reject
  stale timestamps with `ErrExpiredSignature`. Failed deliveries retry and
  dead-letter after `MaxAttempts`, then deliver after `Replay`. With `Workers =
  4` and `MaxPerMerchant = 2`, 6 blocked deliveries for `m_slow` do not stop 2
  deliveries for `m_fast` from finishing.
- **`app` ordered shutdown.** A shutdown during an active payment request:

    - records steps in exact order: `readiness_false` -> `http_shutdown` -> `grpc_graceful_stop` -> `drain_workers` -> `admin_shutdown` -> `close_resources`
    - completes the HTTP response (`201`)
    - delivers both `payment.authorized` and `payment.captured` webhooks with valid HMAC signatures, and marks them `delivered`
    - closes all resources with zero leaked goroutines (`goleak`).

  Under a short `ShutdownTimeout`, a hung webhook target is canceled cleanly
  at deadline.

### Leases, HMAC signing, and dispatcher {#s3-leases-hmac-signing-and-dispatcher}

Implement `internal/webhook/sign.go`, extend `webhook.Store` / `MemStore` and
`pgstore.Webhooks`, add `Dispatcher` using `internal/workpool`, and add
`Webhooks` metrics to `internal/obs`.

```sh
go test -race -v ./internal/webhook ./internal/obs
```

---

## S3 · Finish and explain {#s3-finish-and-explain}

20 minutes.

Finish today's build step until its tests pass. Then answer the question out loud, as you would to a colleague or an interviewer. Take three or four minutes, then open the model answer to compare.

> How does a receiver verify that a webhook came from you and isn't a replay?

??? note "Model answer"
    1. **Sign the body** with HMAC-SHA256 using a secret shared with the merchant, and send the signature in a header.
    2. **Include a timestamp in what you sign,** and have the receiver
       reject requests older than a few minutes. Then nobody can replay a
       captured request later.
    3. **Compare signatures in constant time** (`hmac.Equal`), or the comparison leaks timing.
    4. **Support secret rotation** by allowing two valid secrets for a while.

## Wrap-up

Next: [Day 39 · Bulkheads, backoff and dead letters](day-39.md), which carries on from here.
