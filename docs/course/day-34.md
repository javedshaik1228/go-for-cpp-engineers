# Day 34 · Redis cache-aside

Today merchant lookups get a second cache in Redis, shared across replicas, in the cache-aside pattern.

| | Session | What you do |
|---|---|---|
| S1 | [Learn](#s1-learn) | Redis as L2 cache-aside with TTL jitter; Redis is a cache, never the source of truth; Isolating Redis tests without separate instances |
| S2 | [Build](#s2-build) | Redis merchant cache |
| S3 | [Finish and explain](#s3-finish-and-explain) | Get today's tests green, then answer one question out loud |

**By the end of today** `go test -race ./...` is green, duplicate writes
return the stored response without charging the bank again, a crashed or
timed-out `POST /v1/payments` resumes the same payment on the same bank,
and Redis sits cleanly behind `merchant.Directory` without ever becoming a
single point of failure.

---

## S1 · Learn {#s1-learn}

20 minutes. Read, and run the snippets that look surprising.

### Redis as L2 cache-aside with TTL jitter

<div class="illo" data-illo="ttl-jitter"></div>

Redis sits in front of the database: read it first, fill it on a miss. A
random extra slice of TTL keeps keys warmed together from expiring together.

??? info "What's happening"
    On Day 19 `merchant.Directory` put an in-memory LRU with `singleflight` in
    front of `merchant.Source`. With ten `payd` replicas, each pod still hits
    Postgres independently on every cold start and expiry.

    ```text
    Request ─► Directory (L1 LRU + singleflight) ─► RedisSource (L2 Redis) ─► Source (DB / MemSource)
    ```

    **Cache-aside** means the application reads Redis first; on a miss it reads
    the source of truth, writes the result into Redis with a TTL, and returns
    it. Adding **TTL jitter** (`base + rand.Int64N(jitter)`) spreads expirations
    out when thousands of keys were warmed together after a deploy, avoiding a
    synchronized wave of misses against Postgres.

    ```go
    // JitterTTL returns base plus a uniform random offset in [0, jitter).
    func JitterTTL(base, jitter time.Duration) time.Duration {
        if base <= 0 {
            return 0
        }
        if jitter <= 0 {
            return base
        }
        return base + time.Duration(rand.Int64N(int64(jitter)))
    }
    ```

### Redis is a cache, never the source of truth

If Redis is down or returns an error, `RedisSource` logs a warning and
falls through to `next.ByID` / `next.ByKeyHash`. Requests get slower
because L2 misses go to the database, and authentication keeps working.

---

### Isolating Redis tests without separate instances

Postgres `testdb` clones a template database per test in ~10ms. Redis has
no per-test database clone, and `FLUSHDB` inside parallel tests wipes other
tests' keys. `testredis.Prefix(t)` hands each test a random `t_<rand>:` key
prefix so parallel tests can share one Redis server (or one container)
without interfering with each other.

---

---

## S2 · Build {#s2-build}

20 minutes.

You synced the tests for this stretch on [Day 32](day-32.md#s2-build). If Day 33 isn't green yet, finish it first.

### Redis merchant cache {#s5-redis-merchant-cache}

Write `internal/merchant/redis.go` (`RedisConfig`, `RedisSource`,
`JitterTTL`, `Invalidate`). Then run the suite, linter and integration
tests against the updated `deploy/dev-deps.yaml` pod (or Podman
testcontainers):

```sh
go test -race ./...
go mod tidy
golangci-lint run
TESTCONTAINERS_PROVIDER=podman TESTCONTAINERS_RYUK_DISABLED=true \
  go test -tags=integration -race ./...
```

Smoke test against `dev-deps.yaml` (`make deps-up` starts Postgres on
`:55432` and Redis on `:56379`):

```sh
export PAYD_DATABASE_URL='postgres://payd:payd@127.0.0.1:55432/payd?sslmode=disable'
export PAYD_REDIS_URL='redis://127.0.0.1:56379/0'
go run ./cmd/payd
```

Send a payment with `Idempotency-Key: demo-1`, repeat it (same response,
no second charge), then change `"amount"` with the same key (`422`), and
inspect Redis:

```sh
podman exec payd-deps-redis redis-cli KEYS 'payd:merchant:*'
```

**Stretch.** Move `internal/ratelimit` onto Redis with a single Lua script
running GCRA in integer milliseconds or microseconds so all `payd` replicas
share one rate-limit bucket per merchant. Write a test against `testredis`
first.

??? example "Today's tests"

    === "storetest/idempotency.go"

        ```go
        --8<-- "solutions/day34/internal/storetest/idempotency.go"
        ```

    === "httpapi/idempotency_test.go"

        ```go
        --8<-- "solutions/day34/internal/httpapi/idempotency_test.go"
        ```

    === "merchant/redis_test.go"

        ```go
        --8<-- "solutions/day34/internal/merchant/redis_test.go"
        ```

??? tip "Hint 1: acquire with FOR UPDATE"
    Insert with `ON CONFLICT (merchant_id, key) DO NOTHING`. Only when
    `RowsAffected() == 0`, open a transaction and run
    `SELECT ... FROM idempotency_keys WHERE merchant_id = $1 AND key = $2 FOR UPDATE`.
    Check fingerprint first (422), then completed response (replay), then
    `in_flight && now.Sub(locked_at) < lockTimeout` (409), otherwise re-lock
    with `UPDATE` and return the record to resume.

??? tip "Hint 2: pinning without forgetting"
    In `Router.Authorize`, call `payment.ReportAcquirer(ctx, req.PaymentID, b.Name)`
    before `b.Client.Authorize`. In `Service.Create`, reset to `created`
    (clearing `Acquirer`) only when `req.Acquirer == ""` and
    `errors.Is(err, ErrAcquirerUnavailable)`. Never clear an already-pinned
    acquirer when its breaker happens to reject a retry.

??? tip "Hint 3: response buffering and release"
    Wrap `w` in `idempotent` with a `captureWriter` (`http.Header`,
    `status`, `bytes.Buffer`). Put `defer` cleanup that calls `Release` when
    `done == false`. Call `Complete` only when `cw.status < 500`, then mark
    `done = true` and copy headers, status and body to `w`.

??? tip "Hint 4: Redis cache-aside"
    Encode `Merchant` as JSON with hex-encoded `APIKeyHash` so keys are
    readable in `redis-cli`. On `rdb.Get`, ignore `redis.Nil` and log any
    transport error before falling back to `s.next`; on `rdb.Set`, pass
    `JitterTTL(s.ttl, s.jitter)` and treat write errors as non-fatal.

??? success "Reference solution"

    === "0003_idempotency.sql"

        ```sql
        --8<-- "solutions/day34/migrations/0003_idempotency.sql"
        ```

    === "idempotency.go"

        ```go
        --8<-- "solutions/day34/internal/idempotency/idempotency.go"
        ```

    === "memstore.go"

        ```go
        --8<-- "solutions/day34/internal/idempotency/memstore.go"
        ```

    === "pgstore/idempotency.go"

        ```go
        --8<-- "solutions/day34/internal/pgstore/idempotency.go"
        ```

    === "payment/service.go"

        ```go
        --8<-- "solutions/day34/internal/payment/service.go"
        ```

    === "httpapi/api.go"

        ```go
        --8<-- "solutions/day34/internal/httpapi/api.go"
        ```

    === "merchant/redis.go"

        ```go
        --8<-- "solutions/day34/internal/merchant/redis.go"
        ```

Commit when it's green:

```sh
git add -A && git commit -m "Day 32: idempotency keys with recovery points, Redis L2 cache"
```

---

---

## S3 · Finish and explain {#s3-finish-and-explain}

20 minutes.

Finish today's build step until its tests pass. Then answer the question out loud, as you would to a colleague or an interviewer, in three or four minutes, and open the model answer to compare.

> Walk through what happens when a client sends `POST /v1/payments` with an
> `Idempotency-Key`, and `payd` crashes right after the acquiring bank
> approves the charge but before `payd` replies to the client.

??? note "Model answer"
    **What's being tested.** Whether you think about idempotency as a
    multi-step state machine stored alongside business data rather than a
    dumb response cache in Redis.

    **Senior-level outline.**

    1. **Claim and fingerprint at the edge.** `Acquire` inserts `(merchant_id,
       key)` in Postgres with `in_flight = true`, `locked_at = now()`,
       `recovery_point = 'started'`, and the SHA-256 of `(method, path, body)`.
       Keys are scoped per merchant. A concurrent retry sees `in_flight` and
       gets `409`; a different body with the same key gets `422`.
    2. **Durable checkpoints before side effects.** `Service.Create` creates
       the `Payment` row in `StatusCreated` and records `created` with
       `PaymentID`. Right before calling bank `a1`, `Router` calls
       `ReportAcquirer` to persist `authorizing` with `acquirer = "a1"` in
       Postgres.
    3. **Crash window.** The process dies (`SIGKILL`) after `a1` approves
       and charges the card, before `payd` updates `payments` or writes the
       response. `in_flight` stays `true`, `recovery_point` is `authorizing`,
       `payment_id` is `pay_1`, and `acquirer` is `a1`.
    4. **Client retries with the same key.** If it arrives before
       `LockTimeout` (30s), `Acquire` returns `409`; after `LockTimeout`,
       `Acquire` under `FOR UPDATE` reclaims the stale lock and returns the
       saved `Record`.
    5. **Resume and pin the bank.** `Service.Create` loads `pay_1` instead
       of creating a second payment, sets `AuthRequest.Acquirer = "a1"`, and
       sends the exact same `key + ":authorize"` key to `a1`. `a1`
       deduplicates and returns its original `AuthResult` (`a1-auth-1`) with
       zero second charge.
    6. **Finish and replay.** `payd` moves `pay_1` to `captured`, writes the
       ledger entry, calls `Complete` with `201`, `Location` and the JSON
       body, and clears `in_flight`. Every later retry replays that stored
       response without calling the service or bank.

    **Follow-ups to expect.**

    - *"Why store idempotency keys in Postgres instead of Redis?"* Eviction
      or a failover in Redis loses the record, and recovery points need to
      stay durable next to the `payments` table. Redis is great for the L2
      merchant cache because losing a cache entry only triggers a DB read;
      losing an idempotency key can double-charge.
    - *"What if the client retries while the first request is still running on `a1`?"*
      `Acquire` returns `409 idempotency-in-flight` (`in_flight && now - locked_at < LockTimeout`).
      Pick `LockTimeout` comfortably above the maximum RPC budget so a live
      request isn't stolen mid-flight.
    - *"Why not hash only the JSON body?"* Reusing a key across `/v1/payments`
      and `/v1/payouts` with similar JSON (`{"amount":1000,"currency":"JPY"}`)
      must fail with `422`, so method and path are part of the fingerprint.
    - *"How long do you keep `idempotency_keys` rows?"* Prune rows past a
      retention window (for example 24–72 hours) with a batch job using
      `idempotency_keys_created`.

    **C++ comparison worth saying.** Think of `Acquire` as a distributed
    `try_lock` paired with a persistent write-ahead state machine, not an
    in-memory memoization table: the record persists *where* the workflow is
    before each external RPC so a restarted process can continue from that
    point instead of restarting.

    **Where it comes up.** Fintech and payments design rounds (Money Forward,
    PayPay, Rased, OneBullEx) and the Kafka/idempotency item on the
    [interview checklist](../interview/index.md); see also the
    [5-minute walkthrough](../interview/walkthrough.md#230-data-correctness).

---

## Wrap-up

**Interview checklist items covered today:** idempotency keys with request
fingerprinting and recovery points, and Redis cache-aside with TTL jitter
and graceful fallback. See the [interview checklist](../interview/index.md).

**Further reading** (all free and official):

- [Implementing Stripe-like Idempotency Keys in Postgres](https://brandur.org/idempotency-keys)
  by Brandur Leach
- [IETF draft: The `Idempotency-Key` HTTP Header Field](https://datatracker.ietf.org/doc/draft-ietf-httpapi-idempotency-key-header/)
- [`go-redis` package docs](https://pkg.go.dev/github.com/redis/go-redis/v9) and
  [Redis official commands](https://redis.io/docs/latest/commands/)
- [AWS Builders' Library: Caching challenges and strategies](https://aws.amazon.com/builders-library/caching-challenges-and-strategies/)
  (TTL jitter and stampedes)

**New rows for the [C++ → Go reference](../reference/index.md):**
hiredis / redis++ → `github.com/redis/go-redis/v9`; cache-aside with jitter
→ `RedisSource` decorator + `JitterTTL`; durable request deduplication →
Postgres `(merchant_id, key)` with `FOR UPDATE`, fingerprint and recovery
points.
