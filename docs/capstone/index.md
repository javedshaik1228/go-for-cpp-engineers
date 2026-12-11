# Capstone: `payd`

`payd` is a small payments service with a double-entry ledger. Merchants call
it to take payments. It checks risk, asks a bank to authorize the charge,
records money movements in a ledger, and notifies the merchant through signed
webhooks. You build it one milestone per day, and every milestone exists to
make one senior-level Go topic concrete.

## Payments in five minutes

You don't need payments experience. These are the only terms the course uses.

Merchant
:   A business that accepts payments through `payd`. Each merchant has an API
    key, a webhook URL and a webhook signing secret.

Authorization
:   The bank reserves the customer's funds. **No money moves yet.** An
    authorization can be captured later, or voided.

Capture
:   Claims authorized funds, fully or partly. This is when `payd` records
    money movements in the ledger. A payment created with `capture: true`
    (the default) authorizes and captures in one call.

Void
:   Cancels an authorization that was never captured.

Refund
:   Returns captured money, fully or in parts, never more than was captured.

Acquirer
:   The merchant's bank, which talks to card networks. `payd` routes each
    charge to one of several simulated acquirers over gRPC.

Risk check
:   Fraud scoring before authorization (amount, velocity, device signals).
    `payd` asks several simulated risk services in parallel. They only read
    data, which is what makes it safe to send a duplicate request to a second
    replica when the first is slow (hedging).

Idempotency key
:   A client-chosen unique key on each request that moves money. If the
    client retries after a timeout, `payd` returns the original result instead
    of charging twice.

Double-entry ledger : Every money movement is an **entry** made of
**postings** to accounts. The postings of an entry sum to zero per currency
(debits equal credits). Balances are never stored as the source of truth.
They're the sum of postings. That single invariant catches whole classes of
bugs.

A captured ¥10,000 payment with a 3% fee posts one entry:

| Account | Debit | Credit |
|---|---:|---:|
| `acquirer:a1:receivable` (asset: the acquirer owes us) | ¥10,000 | |
| `merchant:m42:payable` (liability: we owe the merchant) | | ¥9,700 |
| `revenue:fees` | | ¥300 |

Debits (¥10,000) equal credits (¥9,700 + ¥300). A refund posts the mirror
image, so the invariant holds after every entry.

## Architecture

```mermaid
flowchart LR
  M[Merchant client] -->|REST, API key, Idempotency-Key| API[payd HTTP API]
  API --> PS[Payment service]
  PS -->|gRPC fan-out, deadline, hedging| RISK[Risk sims]
  PS -->|gRPC, breaker per bank, keyed retries| ACQ[Acquirer sims]
  PS -->|one tx with postings and outbox| PG[(Postgres)]
  API -.->|rate limit, L2 cache| RD[(Redis)]
  PG --> RELAY[Outbox relay]
  RELAY --> BRK[In-memory partitioned broker]
  BRK --> WH[Webhook dispatcher pool]
  WH -->|HMAC-signed POST| SINK[Webhook sink]
  ADM["Admin on localhost: metrics, pprof, probes"] -.- API
```

Two calls that look alike are handled very differently, and that difference is
a favorite interview topic (Day 25):

- **Risk checks** are reads. `payd` fans out to every checker with a
  deadline, and caps concurrency. It hedges slow checkers: after a delay it
  sends a second request to another replica, and the first answer wins.
- **Authorizations** move money. They're never hedged. `payd` retries them
  only on errors that are safe to retry, always with the **same idempotency
  key**. Retries use backoff and jitter, behind a circuit breaker per
  acquirer.

## Payment lifecycle

```mermaid
stateDiagram-v2
  [*] --> Created
  Created --> Declined: risk rejects
  Created --> Authorized: bank approves
  Created --> Failed: bank declines or all banks down
  Authorized --> Captured
  Authorized --> Voided
  Captured --> PartiallyRefunded
  Captured --> Refunded
  PartiallyRefunded --> Refunded
```

Day 7 encodes this as a transition table, so an illegal move like
`Refunded → Captured` is a typed error instead of a silent corruption.

## Packages and when they appear

Module path in the course repo: `example.com/payd` (yours will differ: the sync script rewrites it).

| Package | Day | Responsibility |
|---|---|---|
| `internal/money` | 1 | `Amount` as int64 minor units plus ISO 4217 currency. Overflow-checked math |
| `internal/ledger` | 4–15 | Accounts, entries, postings, balances, history iterator. `Store` interface and in-memory store (made concurrency-safe on Day 13) |
| `internal/payment` | 7, 22 | Status and transition table (Day 7). `Service` orchestration (Day 22) |
| `internal/risk` | 13–18, 25 | Checker interface, fan-out engine with deadlines and hedging. gRPC adapter on Day 25 |
| `internal/workpool` | 16 | Generic bounded worker pool, reused by webhooks |
| `internal/cache` | 19 | Generic LRU + TTL cache with a singleflight loader |
| `internal/merchant` | 19 | Merchant directory: hashed API keys, webhook secrets, settings |
| `internal/ratelimit` | 22 | Per-merchant token bucket (Redis GCRA as Day 32 stretch) |
| `internal/httpapi` | 22 | Routes, JSON, problem responses, middleware |
| `internal/obs` | 22–27 | slog setup, Prometheus metrics, OpenTelemetry tracing |
| `cmd/payd` | 22 | The service binary and its admin server |
| `proto/risk/v1`, `proto/acquirer/v1` | 25 | Protobuf APIs and generated code |
| `internal/breaker` | 25 | Circuit breaker on atomics |
| `internal/acquirer` | 25 | Bank routing with backoff, jitter and keyed retries |
| `cmd/sim` | 25, 38 | Risk and acquirer simulators. Webhook sink |
| `migrations/`, `internal/pgstore` | 28 | Schema and the Postgres store on pgxpool |
| `internal/storetest`, `internal/testdb` | 28 | Store conformance suite. Postgres for tests (env var or testcontainers) |
| `internal/idempotency` | 32 | Keys, request fingerprints, recovery points |
| `internal/testredis` | 32 | Redis for tests |
| `internal/outbox`, `internal/broker` | 35 | Outbox relay. Partitioned in-memory broker with consumer groups |
| `internal/webhook` | 35–40 | Delivery jobs, signing, dispatcher with retries and DLQ |
| `internal/app` | 38 | Startup order and graceful shutdown |
| `internal/memlimit`, `internal/chaos` | 41 | cgroup-aware `GOMEMLIMIT`. Fault injection behind a build tag |
| `internal/replica` | 44 | A primary, a lagging replica and read-your-writes by LSN token |
| `internal/hlc` | 45 | Lamport and hybrid logical clocks with a maximum-offset check |
| `internal/lease` | 46 | Leases with fencing tokens. The outbox relay runs on one replica (`app.Config.RelayLease`) |
| `internal/shard` | 47–48 | Consistent-hash ring with virtual nodes. Moving a shard while it serves |
| `internal/quorum` | 49 | N/R/W quorum store with HLC versions and read repair |
| `internal/raft` | 50–52 | Raft: elections, log replication, persistence. Tested under `synctest` |
| `internal/saga` | 53 | Saga runner with compensations, a progress log and stable idempotency keys |
| `internal/ratelimit` (Redis) | 54 | GCRA in a Redis Lua script shared by replicas, local fallback |
| `internal/shed` | 55 | Concurrency limit with a short queue, 503 + `Retry-After`. Deadline budgets |
| `internal/membership` | 56 | Gossip heartbeats with suspicion and incarnations |
| `internal/slo`, `deploy/prometheus` | 57 | Error budgets, burn rates and multiwindow alerts, in Go and as Prometheus rules |

Amounts in tests use JPY (no minor unit), INR, SAR, AED and USD (two decimal
places), matching the regions of the companies on your list.

## Running it

From Day 22 on, `go run ./cmd/payd` starts the service with in-process fakes
for banks and risk checks. From Day 25 the simulators run as their own
processes, and from Day 28 Postgres and Redis come from `make deps-up`. Each
day page has the exact commands for that day's demo.

Next: the [API](api.md) and the [security notes](security.md).
