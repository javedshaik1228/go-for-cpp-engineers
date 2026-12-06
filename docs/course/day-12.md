# Day 12 · Dual writes and the outbox

Yesterday you stopped duplicate client requests at the edge with idempotency
keys. Today you close two consistency gaps inside `payd`. First, the Day 10
gap: ledger postings and payment status updates lived in separate queries, so
two concurrent captures could both write ledger entries before the second
update failed with `ErrConflict`. Second, emitting payment events: writing to
Postgres and publishing to a broker as two separate network calls is a dual
write, where a crash in between silently loses the event. Putting `payments`,
`ledger`, and `outbox` into one Postgres transaction solves both together.

| | Session | What you do |
|---|---|---|
| S1 | [Concepts](#s1-concepts) | Dual writes, transactional outbox, partial indexes, `FOR UPDATE SKIP LOCKED`, partitioned brokers, consumer groups, idempotent consumers |
| S2 | [Internals and gotchas](#s2-internals-and-gotchas) | Closing the Day 10 gap, why `Update` runs on a copy under `InTx`, notifying the relay *after* commit, partition compaction |
| S3 | [Build: outbox, webhooks schema, and shared tx](#s3-outbox-webhooks-schema-and-shared-tx) | `0004_outbox.sql`, `0005_webhooks.sql`, `pgstore.Transactor`, `Outbox`, `Webhooks`, `payment.Service.commit` |
| S4 | [Build: partitioned broker and relay](#s4-partitioned-broker-and-relay) | `internal/broker`, `outbox.Relay`, per-key ordering, rebalance redelivery, `testing/synctest` |
| S5 | [Build: idempotent webhook enqueuer](#s5-idempotent-webhook-enqueuer) | `internal/webhook`, `Enqueuer`, `ON CONFLICT (event_id) DO NOTHING`, `cmd/payd` wiring |
| S6 | [Drill](#s6-drill) | Why not publish right after commit |

**By the end of today** `go test -race ./...` is green, concurrent captures on
one payment write at most one ledger entry and one outbox row, an error on any
step rolls back all three stores, and committed payment events flow through the
outbox relay and partitioned broker into deduplicated `webhook_deliveries`.

| C++ you know | Go you'll use today |
|---|---|
| Two-phase manual undo across stores | `payment.Transactor` running `ledger`, `payments`, `outbox` in one Postgres tx |
| Lock-free ring buffer per shard | `broker.Broker`: FNV-1a partitioned topic logs with `ErrFull` backpressure |
| Worker pool draining a work table | `pgstore.Outbox.Drain` (`SELECT ... FOR UPDATE SKIP LOCKED`) + `outbox.Relay` |
| Deterministic unit test with simulated clock | `testing/synctest` for instant `AckTimeout` redelivery tests |

---

## S1 · Concepts {#s1-concepts}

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
    that do not share an atomic commit. Even on Day 10, `Service.capture` had a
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

### Partial indexes and `FOR UPDATE SKIP LOCKED`

`outbox` grows with every payment event in history, while unpublished rows are
usually empty or tiny. Indexing `(seq)` with a partial index keeps scans O(unpublished):

```sql
CREATE INDEX outbox_unpublished ON outbox (seq) WHERE published_at IS NULL;
```

To allow multiple relays to drain in parallel without double-publishing or
blocking each other on row locks, Postgres gives us `FOR UPDATE SKIP LOCKED`:

```sql
SELECT seq, id, topic, partition_key, event_type, payload, created_at
FROM outbox
WHERE published_at IS NULL
ORDER BY seq
LIMIT $1
FOR UPDATE SKIP LOCKED;
```

Relay A locks rows 1..64 and starts publishing them; Relay B concurrently
skips locked rows 1..64 and immediately claims rows 65..128. If Relay A
crashes mid-publish, Postgres rolls back its open transaction and rows 1..64
become claimable immediately.

### Partitioned broker, consumer groups, and idempotent consumers

`internal/broker` models the core semantics of Kafka in ~450 lines of Go:

- **Partitions by key (`FNV-1a`)**: all events with `Key = merchantID` land on
  the same partition in publish order.
- **Consumer groups**: two consumers joining group `"webhooks"` split the
  topic's partitions (`pid % len(members) == idx`). Joining or closing
  rebalances partitions across surviving members. Groups `"webhooks"` and
  `"audit"` track independent cursors over the same topic.
- **At most one in-flight per partition**: holding at most one unacked
  delivery per partition prevents head-of-line out-of-order commits when a
  delivery is nacked or times out.
- **At-least-once redelivery**: `Delivery.Nack()`, `Consumer.Close()` before
  `Ack()`, or exceeding `AckTimeout` rewinds the partition cursor so another
  member picks the message up with `Attempt` incremented.
- **Bounded capacity + compaction**: once *every* active group on the topic
  has acked offset `k`, `compactLocked` drops offsets `<= k` from the
  partition slice. If a consumer falls behind and hits `Config.Capacity`,
  `Publish` returns `ErrFull` rather than growing memory without bound.

Because redelivery is unavoidable, `webhook_deliveries` puts `UNIQUE` on
`event_id` and inserts with `ON CONFLICT (event_id) DO NOTHING`.

---

## S2 · Internals and gotchas {#s2-internals-and-gotchas}

20 minutes. Look closely at what breaks under concurrency and retries.

### Closing the Day 10 gap: order inside the transaction

On Day 10, `Service.capture` posted the ledger entry first and updated the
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
   back (`*p = snapshot`) only after `Run` returns `nil`. Remember from Day 10
   that `InTx` retries the callback on Postgres `40001` or `40P01`: mutating
   caller `*p.Version` on attempt 1 would cause attempt 2 to fail CAS with
   `ErrConflict`.

### Never wake the relay before `COMMIT`

`Service.commit` calls `s.Notify()` *after* `s.runTx(...)` returns `nil`, never
inside the transaction callback. Under Postgres MVCC, an uncommitted `INSERT
INTO outbox` is invisible to the relay's connection until `COMMIT` finishes.
If you signal the relay inside `fn`, it wakes up a microsecond early, sees zero
rows, and goes back to sleep until the next poll tick (100ms wasted latency on
every single payment).

### `Payments.Update` CAS and bank calls stay outside the tx

Notice where `s.Acquirer.Capture` runs: **before** `s.commit`. Holding a
Postgres transaction open across a bank gRPC call pins a pool connection and
row locks for hundreds of milliseconds (or until a timeout) and throttles
throughput to `MaxConns / rpcLatency`. Keep external RPCs outside DB
transactions and let optimistic versioning (`Payment.Version`) plus bank
idempotency keys reconcile races.

### Why `querier` lets stores work both standalone and inside `Transactor`

`pgstore.Ledger`, `pgstore.Payments`, and `pgstore.Outbox` store a `q querier`
interface satisfied identically by `*pgxpool.Pool` (standalone) and `pgx.Tx`
(inside `Transactor`). `Outbox.Drain` still uses `o.pool` directly because it
owns its own `SELECT ... FOR UPDATE SKIP LOCKED` transaction per poll cycle.

### `testing/synctest` for `AckTimeout` without waiting 30s

`broker_test.go` tests `AckTimeout` (5s) redelivery using Go's stdlib
`testing/synctest`. `synctest.Run` creates an isolated bubble with virtual
time; calling `synctest.Wait()` blocks until every goroutine in the bubble is
durably idle, then advances the synthetic clock straight past `5s` in under a
millisecond instead of making `go test -race` sleep for five real seconds.

---

## S3–S5 · Build {#s3-s5-build}

About 60 minutes: one session per step below.

### Start

```sh
cd ~/code/payd
"$COURSE/scripts/sync-tests.sh" 12 . internal/storetest cmd/payd
go test ./...   # migrations, broker, outbox, webhook, payment, pgstore need today's code
```

Two packages are synced cleanly in full when passed: `internal/storetest` (adds
`storetest.Outbox`, `storetest.Webhooks`, and `storetest.AtomicService`) and
`cmd/payd/main.go` (wires `Transactor`, `Outbox`, `broker.Broker`,
`outbox.Relay`, and `webhook.Enqueuer`). If Day 11 isn't finished,
`"$COURSE/scripts/checkpoint.sh" 11 .` restores a working Day 11 tree.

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
  leaves rows unpublished for retry; 4 concurrent relays draining 20 rows see
  each event exactly once. `webhook.Enqueue` deduplicates by `EventID`.
- **`storetest.AtomicService`** (against `MemTransactor` and
  `pgstore.Transactor`). Eight goroutines blocked together inside
  `Acquirer.Capture` race into commit: 1 succeeds, 7 fail with `ErrConflict`,
  the payable account receives one entry, and the outbox contains one
  `payment.captured` envelope. Any error returned from `Tx.Run` reverts payment,
  ledger, and outbox together.
- **`broker`.** Per-key FIFO ordering; consumer group partition split and
  independent group offsets; redelivery on `Nack`, `Close`, and virtual-clock
  `AckTimeout`; `ErrFull` when partition capacity fills and recovery after ack
  compaction; zero goroutine leaks (`goleak`).
- **`payment` pipeline.** `Notify` sees `ob.Pending > 0` (runs post-commit),
  outbox failure rolls back both payment and ledger, and `Create` + `Refund`
  deliver `payment.authorized`, `payment.captured`, and `payment.refunded`
  through `outbox.Relay` -> `broker` -> `webhook.Enqueuer`.

### S3 · Outbox, webhooks schema, and shared tx {#s3-outbox-webhooks-schema-and-shared-tx}

Write `migrations/0004_outbox.sql`, `migrations/0005_webhooks.sql`, update
`pgstore`'s `Ledger` and `Payments` to accept `querier`, add `pgstore.Outbox`,
`pgstore.Webhooks`, and `pgstore.Transactor`, and refactor `payment.Service`
around `commit` plus `MemTransactor`.

```sh
go test -race ./migrations ./internal/outbox ./internal/webhook ./internal/payment
```

### S4 · Partitioned broker and relay {#s4-partitioned-broker-and-relay}

Implement `internal/broker` (`Broker`, `Consumer`, `Publish`, `Join`, `Poll`,
`Ack`, `Nack`, `compactLocked`) and `outbox.Relay` (`Notify`, `DrainOnce`,
`Run`). Make sure `Broker.Poll` cleans up its `time.Timer` on every exit
branch so `goleak` stays quiet.

```sh
go test -race -v ./internal/broker ./internal/outbox
```

### S5 · Idempotent webhook enqueuer and Postgres verification {#s5-idempotent-webhook-enqueuer}

Implement `webhook.Enqueuer.Consume` and `Handle`, verify Postgres end-to-end
against Podman if you have `TEST_DATABASE_URL` or Podman available, and compile
integration tests either way:

```sh
go test -race -count=1 ./...
go test -tags=integration -c ./internal/pgstore ./migrations ./internal/merchant
```

If Podman is running:

```sh
make deps-up DAY=12
TEST_DATABASE_URL=postgres://payd:payd@127.0.0.1:55432/payd?sslmode=disable \
  go test -tags=integration -race -v ./internal/pgstore -run 'Outbox|Webhooks|Atomic'
```

??? example "Today's tests"

    === "storetest/outbox.go"

        ```go
        --8<-- "solutions/day12/internal/storetest/outbox.go"
        ```

    === "broker/broker_test.go"

        ```go
        --8<-- "solutions/day12/internal/broker/broker_test.go"
        ```

    === "payment/atomic_test.go"

        ```go
        --8<-- "solutions/day12/internal/payment/atomic_test.go"
        ```

    === "outbox/outbox_test.go"

        ```go
        --8<-- "solutions/day12/internal/outbox/outbox_test.go"
        ```

    === "webhook/webhook_test.go"

        ```go
        --8<-- "solutions/day12/internal/webhook/webhook_test.go"
        ```

??? tip "Hint 1: rollback in MemTransactor without duplicating validation"
    Add a `Snapshot() func()` method to `ledger.MemStore`,
    `payment.MemRepository`, and `outbox.MemStore`. Under `MemTransactor.mu`,
    capture rollback closures before calling `fn`, and invoke them in reverse
    order if `fn` returns a non-nil error.

??? tip "Hint 2: skipping locked outbox rows in Postgres"
    In `pgstore.Outbox.Drain`, query `WHERE published_at IS NULL ORDER BY seq
    LIMIT $1 FOR UPDATE SKIP LOCKED` inside `InTx`. Pass the batch to `fn`;
    only when `fn` returns `nil`, run `UPDATE outbox SET published_at = now()
    WHERE id = ANY($1)`. A panic, error, or crash rolls back the tx and
    releases the row locks immediately.

??? tip "Hint 3: copying Payment inside InTx retries"
    `pgstore.Payments.Update` increments `p.Version`. Take `snapshot := *p`
    outside `runTx`, copy `probe := snapshot` at the top of each callback
    attempt, write `snapshot = probe` only at the end of the callback, and
    assign `*p = snapshot` only after `runTx` returns `nil`.

??? tip "Hint 4: preserving per-key order across redeliveries"
    Keep `inFlight *inFlight` per `(group, partition)`. While `inFlight != nil`,
    `tryPollLocked` skips that partition (unless `AckTimeout` expired) instead
    of delivering offset `k+1` while offset `k` is still being processed or
    retried.

??? success "Reference solution"

    === "0004_outbox.sql"

        ```sql
        --8<-- "solutions/day12/migrations/0004_outbox.sql"
        ```

    === "0005_webhooks.sql"

        ```sql
        --8<-- "solutions/day12/migrations/0005_webhooks.sql"
        ```

    === "pgstore/tx.go"

        ```go
        --8<-- "solutions/day12/internal/pgstore/tx.go"
        ```

    === "pgstore/outbox.go"

        ```go
        --8<-- "solutions/day12/internal/pgstore/outbox.go"
        ```

    === "pgstore/webhooks.go"

        ```go
        --8<-- "solutions/day12/internal/pgstore/webhooks.go"
        ```

    === "outbox/relay.go"

        ```go
        --8<-- "solutions/day12/internal/outbox/relay.go"
        ```

    === "broker/broker.go"

        ```go
        --8<-- "solutions/day12/internal/broker/broker.go"
        ```

    === "webhook/webhook.go"

        ```go
        --8<-- "solutions/day12/internal/webhook/webhook.go"
        ```

    === "payment/memtx.go"

        ```go
        --8<-- "solutions/day12/internal/payment/memtx.go"
        ```

Commit when it's green:

```sh
git add -A && git commit -m "Day 12: transactional outbox, partitioned broker, atomic capture"
```

---

## S6 · Drill {#s6-drill}

20 minutes. Set the timer, answer out loud as if to an interviewer (aim
for 3–4 minutes), then open the model answer and compare.

> Why not publish the `payment.captured` event directly to Kafka right after
> `tx.Commit()` returns `nil`, instead of maintaining an `outbox` table and
> relay?

??? note "Model answer"
    **What's being tested.** Whether you understand failure windows in a dual
    write, at-least-once guarantees, and how the transactional outbox trades a
    small asynchronous hop for durable consistency without two-phase commit
    (2PC).

    **Senior-level outline.**

    1. **The failure window after `Commit`.** Once `tx.Commit()` succeeds,
       the payment is captured and the customer will be settled. Anything
       between `tx.Commit()` and the broker `ACK` can fail: the process can
       be `SIGKILL`ed on a deploy, the pod can OOM, or the broker can be
       unreachable for ten seconds. Putting the `Publish` *inside* the
       retry loop of the request fails either by dropping the event (if you
       return 201 anyway) or lying with 5xx after the money moved.
    2. **Putting `Publish` *before* `Commit` is worse.** If the broker acks
       and Postgres then rejects `COMMIT` (constraint violation, serialization
       failure, deadlock, or connection drop), downstream consumers have acted
       on a captured payment that does not exist.
    3. **How the outbox closes both windows.** Writing `payments`, `ledger`,
       and `outbox` into one local ACID transaction relies solely on Postgres's
       existing commit. If it commits, the event is durable even if every
       broker node is down for an hour. When brokers recover, the relay picks
       up from `WHERE published_at IS NULL`.
    4. **Practical details in production.** Partial index on `WHERE
       published_at IS NULL` keeps polling fast regardless of history size;
       `FOR UPDATE SKIP LOCKED` lets relays scale horizontally without
       contending on the same batch; the broker preserves per-merchant order
       via partitioning by `merchant_id`; and downstream webhook storage uses
       a `UNIQUE` constraint on `event_id` so at-least-once redeliveries are
       harmless.

    **Follow-ups to expect.**

    - *"Why not use two-phase commit (XA) between Postgres and Kafka?"* XA
      holds locks across coordinator round trips, couples availability (if the
      broker coordinator stalls, DB transactions stall), and most modern
      brokers do not participate in Postgres XA anyway.
    - *"What's the latency cost, and how do you hide it?"* Polling alone adds
      half the poll interval on average. Calling `relay.Notify()` *after*
      `COMMIT` wakes the relay immediately on a buffered channel for normal
      traffic while keeping the poll ticker as the safety net across restarts.
    - *"How do you prune `outbox` over time?"* Partition `outbox` by day or
      delete `WHERE published_at < now() - interval '7 days'` in small chunks
      so vacuum keeps up.
    - *"How does Debezium CDC compare to polling `outbox`?"* Polling with `FOR
      UPDATE SKIP LOCKED` is simpler to operate for modest throughput; CDC
      reads the Postgres WAL instead of polling SQL when write rates climb and
      you want near-zero extra DB read load.

    **C++ comparison worth saying.** Writing to two independent systems (a
    database and a message queue) without a shared transaction is like writing
    state to two separate lock-free queues with a crash possible in between:
    only putting the outgoing message inside the database's single WAL commit
    gives you atomic all-or-nothing durability, and the relay is just a tailer
    turning WAL-committed rows into at-least-once network messages.

    **Where it comes up.** Distributed systems and event-driven payments
    rounds (Money Forward, PayPay, PayMe / Stripe-style design) and the outbox
    / Kafka items on the [interview checklist](../interview/index.md); see also
    the [5-minute walkthrough](../interview/walkthrough.md#230-data-correctness).

---

## Wrap-up

**Interview checklist items covered today:** dual writes and the transactional
outbox, `FOR UPDATE SKIP LOCKED`, partitioned logs with consumer groups and
idempotent consumers, and atomic ledger-plus-state transactions. See the
[interview checklist](../interview/index.md).

**Further reading** (all free and official):

- [PostgreSQL documentation: Explicit Locking (`SKIP LOCKED`)](https://www.postgresql.org/docs/current/explicit-locking.html#LOCKING-ROWS)
  and [Partial Indexes](https://www.postgresql.org/docs/current/indexes-partial.html)
- [Microservices Patterns: Transactional Outbox](https://microservices.io/patterns/data/transactional-outbox.html)
- [Apache Kafka documentation: Consumers and Consumer Groups](https://kafka.apache.org/documentation/#intro_consumers)
- [Go standard library: `testing/synctest`](https://pkg.go.dev/testing/synctest)

**New rows for the [C++ → Go reference](../reference/index.md):**
atomic multi-table write → `Transactor` (`pgstore.InTx`); job queue polling in
SQL → `SELECT ... FOR UPDATE SKIP LOCKED` with partial index; partitioned
event bus → `broker.Broker` with consumer groups + `AckTimeout`; deterministic
virtual time in tests → `testing/synctest`.
