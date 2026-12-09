# Day 39 · Bulkheads, backoff and dead letters

Today webhook delivery gets robust against slow and broken merchants: per-merchant bulkheads, backoff, and a dead-letter queue, proven end to end against a simulated receiver.

| | Session | What you do |
|---|---|---|
| S1 | [Learn](#s1-learn) | Per-merchant bulkhead and head-of-line blocking; Exponential backoff with full jitter, then DLQ; Gotcha while writing the tests: `httptest.Server.Close` waits for hung handlers |
| S2 | [Build](#s2-build) | `sim webhook-sink` and smoke test |
| S3 | [Finish and explain](#s3-finish-and-explain) | Get today's tests green, then answer one question out loud |

**By the end of today** webhooks reach the simulated sink, retry with backoff and land in a dead-letter queue when they give up, and you can explain bulkheads.

---

## S1 · Learn {#s1-learn}

20 minutes. Read, and run the snippets that look surprising.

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

### Exponential backoff with full jitter, then DLQ

When delivery returns non-2xx or hits a transport error:

- If `attempts + 1 < MaxAttempts` (default `5`), compute
  `delay = rand.N(min(MaxBackoff, BaseBackoff * 2^attempt) + 1)` (full jitter)
  and call `ScheduleRetry` with `next_attempt_at = now + delay`.
- Otherwise call `DeadLetter` (`status = 'dead_letter'`), increment
  `payd_webhook_deliveries_total{outcome="dead_letter"}`, and stop retrying
  until an operator invokes `Replay(id)`.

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

---

## S2 · Build {#s2-build}

20 minutes.

You synced the tests for this stretch on [Day 38](day-38.md#s2-build). If Day 38 isn't green yet, finish it first.

### `sim webhook-sink` and smoke test {#s4-sim-webhook-sink-and-smoke-test}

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

---

## S3 · Finish and explain {#s3-finish-and-explain}

20 minutes.

Finish today's build step until its tests pass. Then answer the question out loud, as you would to a colleague or an interviewer, in three or four minutes, and open the model answer to compare.

> One merchant's webhook endpoint is slow. How do you stop it from delaying every other merchant's webhooks?

??? note "Model answer"
    1. **Head-of-line blocking:** one shared queue and pool means a slow endpoint ties up the workers everyone needs.
    2. **Bulkheads:** give each merchant a bounded share of workers (or its own queue), so one merchant can only exhaust its own share.
    3. **Timeouts and backoff:** a short per-attempt timeout, exponential backoff with jitter, and a maximum number of attempts.
    4. **Dead-letter queue:** after the last attempt, park the event for inspection and replay instead of retrying forever.

## Wrap-up

Next: [Day 40 · Ordered shutdown](day-40.md), which carries on from here.
