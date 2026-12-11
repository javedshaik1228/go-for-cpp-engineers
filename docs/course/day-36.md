# Day 36 · Relays and partitioned brokers

Today the relay moves events from the outbox to a partitioned broker, and several relays can share the work without double-publishing, thanks to `SKIP LOCKED`.

| | Session | What you do |
|---|---|---|
| S1 | [Learn](#s1-learn) | Partial indexes and `FOR UPDATE SKIP LOCKED`. Never wake the relay before `COMMIT`. `testing/synctest` for `AckTimeout` without waiting 30s |
| S2 | [Build](#s2-build) | Partitioned broker and relay |
| S3 | [Finish and explain](#s3-finish-and-explain) | Get today's tests green, then answer one question out loud |

**By the end of today** the relay publishes outbox rows to the partitioned broker, and you can explain `FOR UPDATE SKIP LOCKED`.

---

## S1 · Learn {#s1-learn}

20 minutes. Read, and run the snippets that look surprising.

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

Relay A locks rows 1..64 and starts publishing them. Relay B concurrently
skips locked rows 1..64 and immediately claims rows 65..128. If Relay A
crashes mid-publish, Postgres rolls back its open transaction and rows 1..64
become claimable immediately.

### Never wake the relay before `COMMIT`

`Service.commit` calls `s.Notify()` *after* `s.runTx(...)` returns `nil`, never
inside the transaction callback. Under Postgres MVCC, an uncommitted `INSERT
INTO outbox` is invisible to the relay's connection until `COMMIT` finishes.
If you signal the relay inside `fn`, it wakes up a microsecond early, sees zero
rows, and goes back to sleep until the next poll tick (100ms wasted latency on
every single payment).

### `testing/synctest` for `AckTimeout` without waiting 30s

`broker_test.go` tests `AckTimeout` (5s) redelivery using Go's stdlib
`testing/synctest`. `synctest.Run` creates an isolated bubble with virtual
time. Calling `synctest.Wait()` blocks until every goroutine in the bubble is
durably idle, then advances the synthetic clock straight past `5s` in under a
millisecond instead of making `go test -race` sleep for five real seconds.

---

---

## S2 · Build {#s2-build}

20 minutes.

You synced the tests for this stretch on [Day 35](day-35.md#s2-build). If Day 35 isn't green yet, finish it first.

### Partitioned broker and relay {#s4-partitioned-broker-and-relay}

Implement `internal/broker` (`Broker`, `Consumer`, `Publish`, `Join`, `Poll`,
`Ack`, `Nack`, `compactLocked`) and `outbox.Relay` (`Notify`, `DrainOnce`,
`Run`). Make sure `Broker.Poll` cleans up its `time.Timer` on every exit
branch so `goleak` stays quiet.

```sh
go test -race -v ./internal/broker ./internal/outbox
```

---

## S3 · Finish and explain {#s3-finish-and-explain}

20 minutes.

Finish today's build step until its tests pass. Then answer the question out loud, as you would to a colleague or an interviewer, in three or four minutes, and open the model answer to compare.

> How do several relay instances drain one outbox table without publishing the same row twice at the same time?

??? note "Model answer"
    1. **Each relay claims a batch** with `SELECT ... FOR UPDATE SKIP LOCKED LIMIT n`: rows locked by another relay are skipped instead of waited on.
    2. **A partial index** on unsent rows keeps that query fast as the table grows.
    3. **Publish, then mark sent** in the same transaction that holds the locks. A crash before commit releases the rows for another relay.
    4. **Ordering** holds only within a partition key, such as the payment ID, so related events go to the same partition.

## Wrap-up

Next: [Day 37 · Idempotent consumers](day-37.md), which carries on from here.
