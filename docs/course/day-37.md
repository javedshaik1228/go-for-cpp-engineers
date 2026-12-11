# Day 37 · Idempotent consumers

Today the consumer side: a consumer group reads the partitions, and an idempotent consumer turns at-least-once delivery into effectively-once processing.

| | Session | What you do |
|---|---|---|
| S1 | [Learn](#s1-learn) | Partitioned broker, consumer groups, and idempotent consumers |
| S2 | [Build](#s2-build) | Idempotent webhook enqueuer and Postgres verification |
| S3 | [Finish and explain](#s3-finish-and-explain) | Get today's tests green, then answer one question out loud |

**By the end of today**:

- `go test -race ./...` is green.
- Concurrent captures on one payment write at most one ledger entry and one outbox row.
- An error on any step rolls back all three stores.
- Committed payment events flow through the outbox relay and partitioned broker into deduplicated `webhook_deliveries`.

---

## S1 · Learn {#s1-learn}

20 minutes. Read, and run the snippets that look surprising.

### Partitioned broker, consumer groups, and idempotent consumers

`internal/broker` models the core semantics of Kafka in ~450 lines of Go:

- **Partitions by key (`FNV-1a`)**: all events with `Key = merchantID` land on
  the same partition in publish order.
- **Consumer groups**: two consumers joining group `"webhooks"` split the
  topic's partitions (`pid % len(members) == idx`). Joining or closing
  rebalances partitions across surviving members. Groups `"webhooks"` and
  `"audit"` track independent cursors over the same topic.
- **At most one in-flight per partition**: hold at most one unacked delivery
  per partition. That prevents out-of-order commits when a delivery is
  nacked or times out.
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

---

## S2 · Build {#s2-build}

20 minutes.

You synced the tests for this stretch on [Day 35](day-35.md#s2-build). If Day 36 isn't green yet, finish it first.

### Idempotent webhook enqueuer and Postgres verification {#s5-idempotent-webhook-enqueuer}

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
        --8<-- "solutions/day37/internal/storetest/outbox.go"
        ```

    === "broker/broker_test.go"

        ```go
        --8<-- "solutions/day37/internal/broker/broker_test.go"
        ```

    === "payment/atomic_test.go"

        ```go
        --8<-- "solutions/day37/internal/payment/atomic_test.go"
        ```

    === "outbox/outbox_test.go"

        ```go
        --8<-- "solutions/day37/internal/outbox/outbox_test.go"
        ```

    === "webhook/webhook_test.go"

        ```go
        --8<-- "solutions/day37/internal/webhook/webhook_test.go"
        ```

??? tip "Hint 1: rollback in MemTransactor without duplicating validation"
    Add a `Snapshot() func()` method to `ledger.MemStore`,
    `payment.MemRepository`, and `outbox.MemStore`. Under `MemTransactor.mu`,
    capture rollback closures before calling `fn`, and invoke them in reverse
    order if `fn` returns a non-nil error.

??? tip "Hint 2: skipping locked outbox rows in Postgres"
    In `pgstore.Outbox.Drain`, query `WHERE published_at IS NULL ORDER BY seq
    LIMIT $1 FOR UPDATE SKIP LOCKED` inside `InTx`. Pass the batch to `fn`.
    Only when `fn` returns `nil`, run `UPDATE outbox SET published_at = now()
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
        --8<-- "solutions/day37/migrations/0004_outbox.sql"
        ```

    === "0005_webhooks.sql"

        ```sql
        --8<-- "solutions/day37/migrations/0005_webhooks.sql"
        ```

    === "pgstore/tx.go"

        ```go
        --8<-- "solutions/day37/internal/pgstore/tx.go"
        ```

    === "pgstore/outbox.go"

        ```go
        --8<-- "solutions/day37/internal/pgstore/outbox.go"
        ```

    === "pgstore/webhooks.go"

        ```go
        --8<-- "solutions/day37/internal/pgstore/webhooks.go"
        ```

    === "outbox/relay.go"

        ```go
        --8<-- "solutions/day37/internal/outbox/relay.go"
        ```

    === "broker/broker.go"

        ```go
        --8<-- "solutions/day37/internal/broker/broker.go"
        ```

    === "webhook/webhook.go"

        ```go
        --8<-- "solutions/day37/internal/webhook/webhook.go"
        ```

    === "payment/memtx.go"

        ```go
        --8<-- "solutions/day37/internal/payment/memtx.go"
        ```

Commit when it's green:

```sh
git add -A && git commit -m "Day 35: transactional outbox, partitioned broker, atomic capture"
```

---

---

## S3 · Finish and explain {#s3-finish-and-explain}

20 minutes.

Finish today's build step until its tests pass. Then answer the question out loud, as you would to a colleague or an interviewer. Take three or four minutes, then open the model answer to compare.

> Why not publish the `payment.captured` event directly to Kafka right after
> `tx.Commit()` returns `nil`, instead of maintaining an `outbox` table and
> relay?

??? note "Model answer"
    **What's being tested.** Whether you understand failure windows in a
    dual write, and at-least-once guarantees. And how the transactional
    outbox trades a small asynchronous hop for durable consistency, without
    two-phase commit (2PC).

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
       published_at IS NULL` keeps polling fast regardless of history size.
       `FOR UPDATE SKIP LOCKED` lets relays scale horizontally without
       contending on the same batch. The broker preserves per-merchant order
       via partitioning by `merchant_id`. And downstream webhook storage uses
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
      UPDATE SKIP LOCKED` is simpler to operate for modest throughput. CDC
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
    / Kafka items on the [interview checklist](../interview/index.md). See also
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
atomic multi-table write → `Transactor` (`pgstore.InTx`). Job queue polling in
SQL → `SELECT ... FOR UPDATE SKIP LOCKED` with partial index. Partitioned
event bus → `broker.Broker` with consumer groups + `AckTimeout`. Deterministic
virtual time in tests → `testing/synctest`.
