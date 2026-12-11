# Day 35 · Dual writes and the outbox

Yesterday you stopped duplicate client requests at the edge with idempotency
keys. Today you close two consistency gaps inside `payd`. First, the Day 28
gap: ledger postings and payment status updates lived in separate queries, so
two concurrent captures could both write ledger entries before the second
update failed with `ErrConflict`. Second, emitting payment events: writing to
Postgres and publishing to a broker as two separate network calls is a dual
write, where a crash in between silently loses the event. Putting `payments`,
`ledger`, and `outbox` into one Postgres transaction solves both together.

| | Session | What you do |
|---|---|---|
| S1 | [Learn](#s1-learn) | The dual-write problem. The transactional outbox. Closing the Day 10 gap: order inside the transaction. Why `querier` lets stores work both standalone and inside `Transactor`. … |
| S2 | [Build](#s2-build) | Outbox, webhooks schema, and shared tx |
| S3 | [Finish and explain](#s3-finish-and-explain) | Get today's tests green, then answer one question out loud |

**By the end of today** events are written to an outbox in the same transaction as the change they describe, and you can explain the dual-write problem.

| C++ you know | Go you'll use today |
|---|---|
| Two-phase manual undo across stores | `payment.Transactor` running `ledger`, `payments`, `outbox` in one Postgres tx |
| Lock-free ring buffer per shard | `broker.Broker`: FNV-1a partitioned topic logs with `ErrFull` backpressure |
| Worker pool draining a work table | `pgstore.Outbox.Drain` (`SELECT ... FOR UPDATE SKIP LOCKED`) + `outbox.Relay` |
| Deterministic unit test with simulated clock | `testing/synctest` for instant `AckTimeout` redelivery tests |

---

## S1 · Learn {#s1-learn}

20 minutes. Read, and run the snippets that look surprising.

### The dual-write problem

<div class="illo" data-illo="dual-write-comic"></div>

Writing to Postgres and publishing to a broker are two commits that can't
be made atomic. Whichever goes first, a crash between them leaves the two
systems disagreeing.

??? info "What's happening"
    Suppose `payd` captures a payment in Postgres and then calls `broker.Publish`
    in the next line of Go:

    ```text
      Option A: commit DB, then publish       Option B: publish, then commit DB
      ─────────────────────────────────       ─────────────────────────────────
      1. COMMIT payments + ledger             1. Publish payment.captured
      2. (process dies or broker times out)   2. (DB rolls back on ErrConflict / crash)
      ──► Customer charged, no webhook ever   ──► Webhook sent for a payment that never captured
    ```

    No retry loop around `Publish` or order swap fixes this across two systems
    that do not share an atomic commit. Even on Day 28, `Service.capture` had a
    smaller version of the same bug *inside* one Postgres database: `Ledger.Post`
    committed in transaction 1, and `Payments.Update` ran in transaction 2.

### The transactional outbox

<div class="illo" data-illo="outbox"></div>

The transactional outbox writes the event into a table in the same
transaction as the data. A relay publishes it after the commit, at least once.

??? info "What's happening"
    Instead of talking to Postgres and the broker separately, write the event to
    an `outbox` table inside the **same** SQL transaction as the payment update and
    ledger posting:

    ```text
    BEGIN
      UPDATE payments SET version = version + 1, status = 'captured', ...
      INSERT INTO ledger_entries ... / ledger_postings ... / UPDATE ledger_accounts ...
      INSERT INTO outbox (id, topic, partition_key, event_type, payload) ...
    COMMIT
      │
      ▼ (after COMMIT succeeds)
    relay.Notify() ──► Outbox.Drain (FOR UPDATE SKIP LOCKED) ──► broker.Publish ──► UPDATE outbox SET published_at = now()
                                                                        │
                                                                        ▼
                                                           Enqueuer (group "webhooks") ──► webhook_deliveries (ON CONFLICT DO NOTHING)
    ```

    Either all three writes (`payments`, `ledger`, `outbox`) commit together or all
    three roll back. A relay process (or background goroutine) drains unpublished
    rows asynchronously. Because `broker.Publish` might succeed right before the
    relay crashes before setting `published_at`, the relay delivers **at least
    once**, and the consumer side must be idempotent.

### Closing the Day 28 gap: order inside the transaction

On Day 28, `Service.capture` posted the ledger entry first and updated the
payment row second in a separate call. Two concurrent `Capture` requests that
both read `StatusAuthorized` could both call the bank, then both commit ledger
postings before the loser saw `ErrConflict`.

In `payment.Service.commit`, three rules lock this down:

1. Run `Payments.Update`, `Ledger.Post`, and `Outbox.Append` inside one
   `Transactor.Run`.
2. Run `repo.Update` **first**, before `led.Post` and `ob.Append`. When two
   captures race, Postgres locks the `payments` row on `UPDATE`, the winner
   commits `version = v + 1`, and the loser fails cleanly with `ErrConflict`
   without touching the ledger or outbox.
3. Update a **copy** (`probe := snapshot`) inside `Transactor.Run` and copy it
   back (`*p = snapshot`) only after `Run` returns `nil`. Remember from Day 28
   that `InTx` retries the callback on Postgres `40001` or `40P01`: mutating
   caller `*p.Version` on attempt 1 would cause attempt 2 to fail CAS with
   `ErrConflict`.

### Why `querier` lets stores work both standalone and inside `Transactor`

`pgstore.Ledger`, `pgstore.Payments`, and `pgstore.Outbox` store a `q querier`
interface satisfied identically by `*pgxpool.Pool` (standalone) and `pgx.Tx`
(inside `Transactor`). `Outbox.Drain` still uses `o.pool` directly because it
owns its own `SELECT ... FOR UPDATE SKIP LOCKED` transaction per poll cycle.

### `Payments.Update` CAS and bank calls stay outside the tx

Notice where `s.Acquirer.Capture` runs: **before** `s.commit`. Holding a
Postgres transaction open across a bank gRPC call pins a pool connection and
row locks for hundreds of milliseconds (or until a timeout) and throttles
throughput to `MaxConns / rpcLatency`. Keep external RPCs outside DB
transactions and let optimistic versioning (`Payment.Version`) plus bank
idempotency keys reconcile races.

---

## S2 · Build {#s2-build}

20 minutes.

### Start

```sh
cd ~/code/payd
course sync 35 . internal/storetest cmd/payd
go test ./...   # migrations, broker, outbox, webhook, payment, pgstore need today's code
```

Two packages are synced cleanly in full when passed: `internal/storetest` (adds
`storetest.Outbox`, `storetest.Webhooks`, and `storetest.AtomicService`) and
`cmd/payd/main.go` (wires `Transactor`, `Outbox`, `broker.Broker`,
`outbox.Relay`, and `webhook.Enqueuer`). If Day 34 isn't finished,
`course checkpoint 34 .` restores a working Day 34 tree.

### The API to implement

```go
// internal/outbox
var ErrExists error

type Message struct {
    Seq         int64
    ID          string
    Topic       string
    Key         string
    EventType   string
    Payload     []byte
    CreatedAt   time.Time
    PublishedAt *time.Time
}

type Store interface {
    Append(ctx context.Context, msg Message) error
    Drain(ctx context.Context, limit int, fn func(context.Context, []Message) error) (int, error)
    Pending(ctx context.Context) (int, error)
}

func NewMemStore(now ...func() time.Time) *MemStore
func NewRelay(store Store, b *broker.Broker, log *slog.Logger) *Relay
func (r *Relay) Notify()
func (r *Relay) DrainOnce(ctx context.Context) (int, error)
func (r *Relay) Run(ctx context.Context) error

// internal/broker
var ErrFull, ErrClosed error

type Config struct {
    Partitions int
    Capacity   int
    AckTimeout time.Duration // default 30s; <=0 disables timer
    Now        func() time.Time
}
type Message struct { Topic string; Partition int; Offset int64; Key string; Value []byte; Attempt int }
type Delivery struct { Message /* ... */ }
func (d *Delivery) Ack()
func (d *Delivery) Nack()
func New(cfg Config) *Broker
func (b *Broker) PartitionFor(key string) int
func (b *Broker) Publish(ctx context.Context, topic, key string, value []byte) (int, int64, error)
func (b *Broker) Join(group, topic string) *Consumer
func (c *Consumer) Poll(ctx context.Context) (*Delivery, error)
func (c *Consumer) Close() error
func (b *Broker) Close() error

// internal/webhook
type EventEnvelope struct { ID, Type string; CreatedAt time.Time; Data json.RawMessage }
type Delivery struct { ID, EventID, MerchantID, EventType string; Payload []byte; Status string; Attempts int; CreatedAt time.Time }
type Store interface {
    Enqueue(ctx context.Context, d Delivery) (inserted bool, err error)
    List(ctx context.Context, merchantID string) ([]Delivery, error)
}
func NewMemStore(now ...func() time.Time) *MemStore
type Enqueuer struct { Store Store; Logger *slog.Logger }
func (e *Enqueuer) Consume(ctx context.Context, c *broker.Consumer) error
func (e *Enqueuer) Handle(ctx context.Context, merchantID string, payload []byte) error

// internal/payment (additions)
const (
    EventsTopic     = "payment.events"
    EventAuthorized = "payment.authorized"
    EventCaptured   = "payment.captured"
    EventVoided     = "payment.voided"
    EventRefunded   = "payment.refunded"
    EventDeclined   = "payment.declined"
    EventFailed     = "payment.failed"
)
type Transactor interface {
    Run(ctx context.Context, fn func(ledger.Store, Repository, outbox.Store) error) error
}
type Service struct {
    // ... existing fields ...
    Outbox outbox.Store
    Tx     Transactor
    Notify func()
}
func NewMemTransactor(l ledger.Store, p Repository, ob outbox.Store) *MemTransactor

// internal/pgstore (additions)
func NewTransactor(pool *pgxpool.Pool) *Transactor
func NewOutbox(pool *pgxpool.Pool) *Outbox
func NewWebhooks(pool *pgxpool.Pool) *Webhooks
```

Rules the tests check:

- **`migrations`.** `Up` and concurrent `Up` apply
  `[0001_ledger 0002_payments 0003_idempotency 0004_outbox 0005_webhooks]`.
- **`storetest.Outbox` and `storetest.Webhooks`** (against both `MemStore` and
  Postgres). Duplicate `outbox.Append` fails with `ErrExists`. Failed `Drain`
  leaves rows unpublished for retry. 4 concurrent relays draining 20 rows see
  each event exactly once. `webhook.Enqueue` deduplicates by `EventID`.
- **`storetest.AtomicService`** (against `MemTransactor` and
  `pgstore.Transactor`). Eight goroutines blocked together inside
  `Acquirer.Capture` race into commit: 1 succeeds, 7 fail with `ErrConflict`,
  the payable account receives one entry, and the outbox contains one
  `payment.captured` envelope. Any error returned from `Tx.Run` reverts payment,
  ledger, and outbox together.
- **`broker`.** Per-key FIFO ordering. Consumer group partition split and
  independent group offsets. Redelivery on `Nack`, `Close`, and virtual-clock
  `AckTimeout`. `ErrFull` when partition capacity fills and recovery after ack
  compaction. Zero goroutine leaks (`goleak`).
- **`payment` pipeline.** `Notify` sees `ob.Pending > 0` (runs post-commit),
  outbox failure rolls back both payment and ledger, and `Create` + `Refund`
  deliver `payment.authorized`, `payment.captured`, and `payment.refunded`
  through `outbox.Relay` -> `broker` -> `webhook.Enqueuer`.

### Outbox, webhooks schema, and shared tx {#s3-outbox-webhooks-schema-and-shared-tx}

Write `migrations/0004_outbox.sql`, `migrations/0005_webhooks.sql`, update
`pgstore`'s `Ledger` and `Payments` to accept `querier`, add `pgstore.Outbox`,
`pgstore.Webhooks`, and `pgstore.Transactor`, and refactor `payment.Service`
around `commit` plus `MemTransactor`.

```sh
go test -race ./migrations ./internal/outbox ./internal/webhook ./internal/payment
```

---

## S3 · Finish and explain {#s3-finish-and-explain}

20 minutes.

Finish today's build step until its tests pass. Then answer the question out loud, as you would to a colleague or an interviewer, in three or four minutes, and open the model answer to compare.

> Why can't a service write to its database and then publish to Kafka, and what does the transactional outbox do instead?

??? note "Model answer"
    1. **Dual write:** the two writes can't be atomic. A crash between them, or a failed publish, leaves the database and the stream disagreeing.
    2. **The outbox:** write the event to an outbox table in the same transaction as the business change, so both happen or neither does.
    3. **A relay** reads the outbox and publishes, marking rows as sent. It may publish twice after a crash, so delivery is at-least-once.
    4. **Consumers must be idempotent**, deduplicating by event ID.

## Wrap-up

Next: [Day 36 · Relays and partitioned brokers](day-36.md), which carries on from here.
