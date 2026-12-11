# The 5-minute payd walkthrough

"Walk me through something you built" comes up in almost every senior loop.
This is the script for `payd`, framed as the scatter-gather orchestrator
item on the [readiness checklist](index.md). It covers bounded fan-out under
a deadline, hedging only where it's safe, circuit breakers, and the data
correctness underneath. You rehearse it as the Day [41](../course/day-41.md)
drill.

!!! tip "How to rehearse"
    Time yourself. Five minutes is about 650 spoken words, so the script is
    an outline, not prose to memorize. Draw the diagram as you talk. Stop
    at 5:00 even if you're mid-sentence, and note where you ran long. The
    interviewer will pick a box and dig in. That's the point.

## Minute by minute

| Time | Section | Say |
|---|---|---|
| 0:00–0:30 | Problem and constraints | What `payd` is, and the two rules: never lose or duplicate money. Stay up when banks and risk vendors don't |
| 0:30–1:00 | Request path | Merchant → REST → auth, rate limit, idempotency → payment service |
| 1:00–1:45 | Risk fan-out | Deadline, bounded concurrency, hedging for reads |
| 1:45–2:30 | Acquirer routing | Breaker per bank, keyed retries, never hedged |
| 2:30–3:30 | Data correctness | Ledger invariant, row locking, idempotency keys |
| 3:30–4:15 | Events | Outbox, relay, partitioned broker, signed webhooks |
| 4:15–5:00 | Operations | Shutdown order, metrics, pprof, containers |

### 0:00 · Problem and constraints

- `payd` is a payments service with a double-entry ledger. Merchants create
  payments over REST. `payd` checks risk, asks a bank to authorize, records
  the money movement, and tells the merchant through webhooks.
- Two constraints drive every decision. Money is never lost or moved twice,
  even when clients retry and processes crash. And the service degrades,
  rather than fails, when a bank or a risk vendor is slow or down.

### 0:30 · Request path

- `POST /v1/payments` with an API key and an `Idempotency-Key`. The API key
  is stored hashed and compared in constant time. A per-merchant token
  bucket rate-limits. JSON is strict and size-capped.
- The idempotency layer runs before any work. A replay returns the stored
  response. A key reused with a different body gets `422`, and a key still
  in progress gets `409`.

### 1:00 · Risk fan-out

- Risk checks are reads, so they're the place to buy latency with
  redundancy. The payment service fans out to every checker with
  errgroup, a concurrency limit, and a deadline derived from the request's
  context.
- Slow checkers get **hedged**: after a delay near the checker's p95, a
  second request goes to another replica. The first answer wins, and its
  context cancels the slower one. Hedging is safe only because the calls are
  idempotent.
- When the deadline passes, partial results feed a policy decision: fail
  open or fail closed, possibly depending on the amount. Say which you
  implemented and why.

### 1:45 · Acquirer routing

- Authorization moves money, so it's **never hedged**: two concurrent
  authorizations could charge twice.
- Each bank sits behind its own circuit breaker, built on atomics. It's
  closed, then open after a failure threshold, then half-open to let a probe
  through after a cool-down. An open breaker fails fast and routing moves to
  the next bank. If every breaker is open, the client gets a `503` that's
  safe to retry with the same key.
- Retries happen only on errors that are safe to retry, with exponential
  backoff and full jitter. They always use the **same idempotency key**, so
  the bank deduplicates. A timeout is an *unknown* outcome, not a failure:
  retry with the same key or query the status, never re-authorize under a
  new key.

### 2:30 · Data correctness

- The ledger is double-entry: every entry's postings sum to zero per
  currency, and balances are derived from postings. A capture writes the
  payment state change, its postings and an outbox row in **one
  transaction**.
- Concurrent debits lock the affected account rows with `SELECT ... FOR
  UPDATE` in account-ID order, so two transfers can't deadlock each other.
  Where I used serializable isolation, the store retries on SQLSTATE
  `40001`.
- The idempotency key, the request fingerprint and recovery points live in
  Postgres, next to the data they protect. So a crash mid-request resumes
  from the last recovery point instead of charging again.

### 3:30 · Events

- Publishing to a broker after commit is a dual write: a crash between the
  two loses the event. The outbox row commits with the data. A relay polls
  with `FOR UPDATE SKIP LOCKED`, so several relays never grab the same rows,
  and publishes to a partitioned broker keyed by merchant.
- Delivery is at least once. Webhooks go out from a leased worker pool,
  HMAC-signed over a timestamp and the raw body, retried with backoff, and
  dead-lettered after the last attempt. Merchants dedupe on the event ID.
- In production the in-memory broker becomes Kafka: same partition key,
  consumer groups, idempotent consumers.

### 4:15 · Operations

- On `SIGTERM`:

    1. Flip `/readyz` to failing, and wait for the load balancer to notice.
    2. Call `http.Server.Shutdown` to drain in-flight requests.
    3. Stop the outbox relay.
    4. Let webhook workers finish or release their leases.
    5. Close the database and Redis pools.

    The gRPC simulators use `GracefulStop` with a `Stop` fallback.

- RED metrics per endpoint and per bank, structured logs with request IDs,
  traces across the gRPC calls, and pprof on a localhost-only admin port.
- A distroless, non-root container. `GOMAXPROCS` follows the cgroup CPU
  limit on its own since Go 1.25. `GOMEMLIMIT` is set just under the memory
  limit, because the runtime doesn't derive it.

## The whiteboard

Draw it left to right as you talk. The numbers match the minute sections.

```mermaid
flowchart LR
  M["Merchant"] -->|"1 REST, API key, Idempotency-Key"| API["HTTP API: auth, rate limit, idempotency"]
  API --> PS["Payment service"]
  PS -->|"2 fan-out: deadline, limit, hedge"| RISK["Risk checkers x N"]
  PS -->|"3 authorize: breaker per bank, keyed retries, no hedging"| ACQ["Acquirers"]
  PS -->|"4 one tx: state, postings, outbox row"| PG[("Postgres")]
  API -.->|"rate limit, L2 cache"| RD[("Redis")]
  PG -->|"5 relay, SKIP LOCKED"| BRK["Partitioned broker"]
  BRK --> WH["Webhook pool: HMAC, retries, DLQ"]
  WH --> SINK["Merchant endpoint"]
  ADM["Admin on 127.0.0.1: metrics, pprof, probes"] -.- API
```

On a real whiteboard, draw boxes 1–4 first and add the event pipeline only
when you reach minute 3:30. A diagram that grows with the story is easier to
follow than one drawn up front.

## Numbers to quote

Interviewers trust measured numbers more than adjectives. These are targets
you measure on your own machine on Day [41](../course/day-41.md). Fill the
last column in, note the hardware, and quote them as "on my laptop".

| Metric | How to measure | Your number |
|---|---|---|
| `POST /v1/payments` p50 and p99 at a fixed request rate | A load generator against `cmd/payd` with simulators running | Measure and fill in |
| Risk fan-out p99, with and without hedging | Simulator latency injection, both settings | Measure and fill in |
| Share of risk calls that were hedged | A counter on hedged requests | Measure and fill in |
| Allocations per ledger posting | `go test -bench -benchmem`, compared with `benchstat` | Measure and fill in |
| Time for a breaker to open, and to close again | Kill a bank simulator, watch breaker state metrics | Measure and fill in |
| Outbox relay lag p99 | Commit time to publish time, as a histogram | Measure and fill in |
| Webhook delivery p99 and DLQ count under faults | The webhook sink with injected failures | Measure and fill in |
| Memory at steady load vs `GOMEMLIMIT` | Container memory metrics, `runtime/metrics` | Measure and fill in |
| `GOMAXPROCS` inside the pod | Log it at startup | Measure and fill in |

!!! info "Optional: gRPC load with ghz"
    [ghz](https://ghz.sh/) is an open-source load-testing tool for gRPC
    services. Pointed at the risk or acquirer simulator, it reports latency
    percentiles and throughput at a set concurrency. That's a clean way to
    get the "risk checker p99" number on its own. It's optional, and the
    course doesn't pin a version. If you use it, install the current release
    from its site, and quote its output next to your end-to-end numbers.

## Likely deep dives

??? question "Why hedge risk checks but never authorizations?"
    Risk checks are idempotent reads: a duplicate costs only load. A
    duplicate authorization can charge the customer twice. Authorizations
    get retries with the same idempotency key instead, so the bank
    deduplicates.

??? question "How does the circuit breaker work, and why atomics instead of a mutex?"
    State (closed, open, half-open) and counters live in atomic values. So
    the hot path is a load and an add, with no lock contention across
    hundreds of concurrent requests. Transitions use compare-and-swap, so
    when the cool-down ends exactly one goroutine wins the move to half-open
    and sends the probe.

??? question "What happens if the process crashes right after the bank approves?"
    The idempotency record holds a recovery point before the bank call.
    The client retries with the same key. `payd` resumes from that point and
    re-sends the authorization with the same key, and the bank returns its
    original answer. No second charge, no lost authorization.

??? question "Two captures debit the same account at once. What stops an overdraw?"
    Both transactions lock the account rows with `SELECT ... FOR UPDATE` in
    the same order. The second waits, re-reads the balance after the first
    commits, and fails the check if funds are gone. Ordering prevents
    deadlock.

??? question "Why not publish to the broker right after the commit?"
    A crash between commit and publish loses the event forever, and
    publishing before commit can announce something that rolls back. The
    outbox makes the event part of the same transaction.

??? question "How do you know the fan-out doesn't leak goroutines?"
    Every goroutine selects on the context, and result channels are buffered
    so a late sender never blocks. Tests run goleak and `testing/synctest`
    scenarios for timeouts and early failures.

??? question "What would you change to run this at 10x the traffic?"
    Measure first: profile under load to find the real limit. Then the usual
    order: more stateless API replicas, and Postgres connection pool tuning
    with read replicas for `GET`s. Next, Kafka instead of the in-memory
    broker, sharding hot merchant accounts, and moving the outbox relay to
    change data capture.

## Trade-offs to volunteer

Saying these before you're asked shows you know where the design bends.

- **In-memory broker instead of Kafka.** Keeps the project self-contained,
  but it loses whatever it holds on restart. Say when your relay marks an
  outbox row done, what that means for events in flight, and what Kafka's
  durable log would change.
- **Hedging costs load.** Each hedged call is extra work for the risk
  service. A hedge delay near p95 keeps the extra share small. Measure it.
- **Fail open vs fail closed on risk timeouts.** Open protects conversion,
  closed protects against fraud. A policy by amount is a reasonable middle.
- **One Postgres primary.** Simple and strongly consistent. It's the
  scaling ceiling and a single point of failure without a failover setup.
- **Polling outbox vs CDC.** Polling is easy to reason about and adds
  query load. CDC from the write-ahead log scales better and adds a moving
  part.
- **At-least-once webhooks.** Exactly-once delivery to a third party isn't
  achievable, so deduplication is pushed to the merchant with event IDs
  and `updated_at` for ordering.
- **Redis is a cache, never the source of truth.** If it's down, requests
  slow down. They don't become wrong.
