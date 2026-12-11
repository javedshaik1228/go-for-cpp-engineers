# API

The contract `payd` grows into. Day 22 implements the endpoints and ships the
same contract as `api/openapi.yaml`. Day 32 makes `Idempotency-Key` mandatory
on writes. Days 35–40 add the webhooks.

## Conventions

- JSON in and out. Unknown fields in a request are rejected, bodies are
  capped at 64 KiB.
- Amounts are **integers in minor units** (`10000` JPY is ¥10,000, and `1050` USD is $10.50) with an ISO 4217 `currency`. Never floats.
- IDs are prefixed, time-ordered UUIDv7 strings: `pay_…`, `ref_…`, `evt_…`.
- Timestamps are RFC 3339 in UTC.

## Authentication

Every `/v1` request carries the merchant's secret API key:

```http
Authorization: Bearer payd_sk_test_9f3c…
```

`payd` stores only a SHA-256 hash of each key and compares hashes in constant
time. A merchant can only ever see its own resources. There's no endpoint that
takes another merchant's ID.

## Endpoints

| Method and path | Purpose | Success |
|---|---|---|
| `POST /v1/payments` | Create a payment: risk check, authorize, and capture unless `capture: false` | `201` |
| `GET /v1/payments/{id}` | Fetch a payment | `200` |
| `POST /v1/payments/{id}/capture` | Capture an authorized payment, optionally a smaller `amount` | `200` |
| `POST /v1/payments/{id}/void` | Cancel an uncaptured authorization | `200` |
| `POST /v1/payments/{id}/refunds` | Refund part or all of the captured amount | `201` |
| `GET /v1/balance` | The authenticated merchant's payable balance per currency | `200` |

### Create a payment

```http
POST /v1/payments
Authorization: Bearer payd_sk_test_9f3c…
Idempotency-Key: 6f1e0c1e-5d55-4c39-9b8e-0c1f2f7d7a11
Content-Type: application/json

{"amount": 10000, "currency": "JPY", "source": "tok_ok", "capture": true}
```

```json
{
  "id": "pay_01936f3a-6b7e-7c2a-9a51-3c8d1f2e4b60",
  "status": "captured",
  "amount": 10000,
  "currency": "JPY",
  "amount_captured": 10000,
  "amount_refunded": 0,
  "acquirer": "a1",
  "risk": {"decision": "allow", "score": 12},
  "created_at": "2026-12-01T09:30:00Z",
  "updated_at": "2026-12-01T09:30:00Z"
}
```

A payment the bank declines is still created (`201`) with
`status: "failed"`. A payment the risk engine rejects comes back
`status: "declined"`. The resource exists either way, so a retry with the same
idempotency key returns the same answer.

`source` is an opaque token. `payd` never sees card numbers. The simulators
understand a few test tokens (`tok_ok`, `tok_decline`, `tok_risky`) so you can
drive each branch.

## Errors

Errors use RFC 9457 problem details (`Content-Type: application/problem+json`):

```json
{
  "type": "https://payd.example/problems/invalid-transition",
  "title": "Payment can't make that transition",
  "status": 409,
  "detail": "payment pay_01936f3a… is refunded; capture requires authorized",
  "instance": "/v1/payments/pay_01936f3a…/capture"
}
```

| Status | When |
|---|---|
| `400` | Malformed JSON, unknown fields, invalid amount or currency |
| `401` | Missing or unknown API key |
| `404` | No such payment for this merchant |
| `409` | Illegal state transition, or the same idempotency key is still in progress |
| `413` | Body over 64 KiB |
| `422` | Idempotency key reused with a different request body |
| `429` | Rate limit exceeded. `Retry-After` says when to try again |
| `503` | Every acquirer is unavailable (circuit breakers open). Safe to retry with the same key |

## Webhooks

`payd` POSTs an event to the merchant's URL after each state change:
`payment.authorized`, `payment.captured`, `payment.voided`,
`payment.refunded`, `payment.declined`, `payment.failed`.

```http
POST /webhooks/payd
Payd-Event-Id: evt_01936f3a-7d1c-7e0b-8b9a-5e2f0c4d1a22
Payd-Signature: t=1764581400,v1=5b1f…e9
Content-Type: application/json

{"id": "evt_01936f3a…", "type": "payment.captured", "created_at": "…", "data": { …payment… }}
```

- **Signature**: `v1` is the hex HMAC-SHA256 of `"{t}.{raw body}"` with the
  merchant's webhook secret. Receivers recompute it, compare in constant time,
  and reject timestamps more than 5 minutes old (replay protection).
- **Delivery is at least once.** Deduplicate on `Payd-Event-Id`.
- **Retries** use exponential backoff with full jitter. After the last
  attempt the event goes to a dead-letter queue an operator can replay.
- **Ordering** is per merchant on the happy path, but a retried event can
  arrive after a newer one. Use the payment's `updated_at` to discard stale
  updates.

## Admin endpoints

A second listener, bound to `127.0.0.1` only:

| Path | Purpose |
|---|---|
| `/metrics` | Prometheus metrics |
| `/livez` | The process is alive (no dependency checks) |
| `/readyz` | Ready for traffic. Turns false at the start of shutdown |
| `/debug/pprof/` | Profiles. Never exposed beyond localhost |
