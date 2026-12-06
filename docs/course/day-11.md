# Day 11 · Idempotency keys and Redis

Retries at the client and network layer keep payments from failing on a
blip, and create the opposite risk: charging a customer twice when the first
request succeeded and only the response was lost. Today you close that gap
from the outside in. Writes require an `Idempotency-Key` stored in Postgres
alongside a request fingerprint, a lock for in-flight duplicates (`409`), a
mismatch check (`422`), and durable recovery points that remember which
payment ID and which bank an interrupted attempt reached. Then you put
Redis in front of merchant lookups as a cache-aside L2 with TTL jitter.

| | Session | What you do |
|---|---|---|
| S1 | [Concepts](#s1-concepts) | Idempotency keys, fingerprints, recovery points, `409` vs `422`, cache-aside in Redis, TTL jitter, graceful degradation |
| S2 | [Internals and gotchas](#s2-internals-and-gotchas) | Crash mid-charge and bank pinning, why `ErrAcquirerUnavailable` clears only an unpinned attempt, stale lock expiry, Redis is a cache |
| S3 | [Build: idempotency store and migration](#s3-idempotency-store-and-migration) | `0003_idempotency.sql`, `internal/idempotency`, `pgstore.Idempotency`, conformance suite |
| S4 | [Build: recovery points and HTTP replay](#s4-recovery-points-and-http-replay) | `Service.Create` / `Payout` resume hooks, `Router` bank reporting, `httpapi` replay, `409` and `422` |
| S5 | [Build: Redis merchant cache](#s5-redis-merchant-cache) | `merchant.RedisSource` with `JitterTTL`, `Invalidate`, `dev-deps.yaml` Redis pod |
| S6 | [Drill](#s6-drill) | Idempotency end to end, crash included, out loud |

**By the end of today** `go test -race ./...` is green, duplicate writes
return the stored response without charging the bank again, a crashed or
timed-out `POST /v1/payments` resumes the same payment on the same bank,
and Redis sits cleanly behind `merchant.Directory` without ever becoming a
single point of failure.

| C++ you know | Go you'll use today |
|---|---|
| Middleware checking a `std::unordered_map` of request keys | `idempotency.Store`: `Acquire`, `Checkpoint`, `Complete`, `Release` |
| `std::atomic_flag` lease with a timeout | `(merchant_id, key)` row with `in_flight` + `locked_at` + `DefaultLockTimeout` |
| hiredis / redis++ client | `github.com/redis/go-redis/v9` (`redis.UniversalClient`) |
| Decorator pattern around a repository | `merchant.NewRedisSource(rdb, next, cfg)` implementing `merchant.Source` |

---

## S1 · Concepts {#s1-concepts}

20 minutes. Read, and run the snippets that look surprising.

### Why bank-side keys aren't enough

<div class="illo" data-illo="idem-comic"></div>

An idempotency key turns a client's retry into a replay of the first
response instead of a second payment.

??? info "What's happening"
    On Day 9 you gave `Acquirer.Authorize` an `IdempotencyKey` derived from
    the request key. That stops the bank from charging twice *if* `payd` sends
    the exact same `PaymentID` and key to the exact same bank. Without a
    durable key table at `payd`'s edge, a client retry after a `504` or a
    process crash runs `Service.Create` from scratch: a new `pay_` ID, a second
    row in Postgres, and possibly a second bank `a2` if `a1`'s breaker tripped.

    ```text
    POST /v1/payments (Idempotency-Key: k1)
      │
      ├─► Fingerprint(method, path, rawBody)
      │
      ├─► Acquire(merchantID, key, fp)
      │      ├─ different fp          ──► 422 idempotency-mismatch
      │      ├─ completed (status > 0)──► replay stored status, Location, body
      │      ├─ in_flight & fresh     ──► 409 idempotency-in-flight
      │      └─ new or unlocked/stale ──► run handler with recovery hook
      │
      ├─► Checkpoint("created", pay_1, "")
      ├─► Checkpoint("authorizing", pay_1, "a1")  (before RPC leaves payd)
      └─► Complete(201, Location, body)  or  Release() on 5xx
    ```

### Fingerprinting and status codes

`idempotency.Fingerprint(method, path, body)` hashes all three separated by
null bytes (`0x00`) with SHA-256. Storing the body hash rather than the
raw payload keeps card tokens and arbitrary request bodies out of the key
table and compares in fixed space.

| Outcome of `Acquire` | HTTP status | Why |
|---|---|---|
| Key used with a different method, path or body | `422` (`idempotency-mismatch`) | Prevents silent reuse of a client's stale key for a different charge |
| Same request, first attempt still running | `409` (`idempotency-in-flight`) | Stops two parallel retries from racing each other; client retries shortly |
| Same request, first attempt finished (`< 500`) | Stored `200`/`201`/`4xx` | Replays `Location` and body verbatim without touching the service or bank |
| Same request, first attempt returned `5xx` or crashed | Resumes | `Release` (on `5xx`) or lock expiry (on crash) frees the key to resume |

From today on, `Idempotency-Key` is **mandatory** on every write endpoint
(`POST /v1/payments`, `/capture`, `/void`, `/refunds`, `/payouts`). Missing
or overlong (`> 255` bytes) headers return `400`.

### Recovery points (Brandur Leach's pattern)

An idempotency table that only records "started" and "finished" still gets
into trouble when a request fails halfway through. Following Brandur
Leach's Stripe design, each checkpoint persists *how far* the request got:

1. `started`: key claimed, nothing created yet.
2. `created`: `Payment` row persisted in Postgres (`PaymentID` saved).
3. `authorizing`: `Router` is about to call bank `a1` (`Acquirer` saved).
4. `authorized`: bank approved and `Payment` moved to `StatusAuthorized`.
5. `completed`: response serialized and stored; all later retries replay it.

On retry, `Service.Create` loads the saved `PaymentID` instead of calling
`newID("pay_")` again, skips steps whose state is already persisted, and
pins `AuthRequest.Acquirer` to the saved bank.

### Redis as L2 cache-aside with TTL jitter

<div class="illo" data-illo="ttl-jitter"></div>

Redis sits in front of the database: read it first, fill it on a miss. A
random extra slice of TTL keeps keys warmed together from expiring together.

??? info "What's happening"
    On Day 7 `merchant.Directory` put an in-memory LRU with `singleflight` in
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

## S2 · Internals and gotchas {#s2-internals-and-gotchas}

20 minutes.

### Pinning the bank before the RPC leaves

Look at the race between a crash and a bank call: if `payd` recorded the
acquirer only *after* `Authorize` returned `ErrOutcomeUnknown`, a `SIGKILL`
or container OOM while waiting for `a1`'s TCP socket would leave `Acquirer`
empty in the idempotency row. A retry after the pod restarts wouldn't know
which bank might have charged the card.

Instead, `acquirer.Router.Authorize` invokes `payment.ReportAcquirer(ctx, req.PaymentID, b.Name)`
*right before* calling `b.Client.Authorize`. That checkpoints
`PointAuthorizing` with `a1` before the RPC leaves `payd`.

### The subtle trap when ErrAcquirerUnavailable returns

If `a1` returns `ErrAcquirerUnavailable` (nothing happened at `a1`) and
`Router` fails over to `a2`, `ReportAcquirer` updates the checkpoint to
`a2`. If `a2` *also* returns `ErrAcquirerUnavailable`, no bank charged.

`Service.Create` resets the checkpoint back to `created` (clearing
`acquirer`) **only when `req.Acquirer == ""` and `errors.Is(err, ErrAcquirerUnavailable)`**.
Look closely at why that `req.Acquirer == ""` guard matters: if an earlier
attempt already timed out on `a1` (so `req.Acquirer == "a1"` is pinned)
and on retry `a1`'s circuit breaker happened to be open, `Router` returns
`ErrAcquirerUnavailable` from `b1.Breaker.Allow()`. Clearing `req.Acquirer`
there would let the *next* retry wander over to `a2` and double-charge.

### Stale locks after a process crash

`Release` runs in a `defer` when a handler returns a `5xx` or panics, so
transient errors let the client retry immediately. A hard crash (`SIGKILL`,
node reboot) skips every `defer` and leaves `in_flight = true` in Postgres.

`Acquire` compares `now.Sub(locked_at)` against `LockTimeout` (30s by
default) inside `SELECT ... FOR UPDATE`:

- Younger than `LockTimeout`: another worker is genuinely still running the
  request, so return `ErrInFlight` (`409`).
- At least `LockTimeout`: assume the previous worker died, atomically update
  `locked_at = now` under the row lock, and return the saved `Record` so
  this worker resumes from `RecoveryPoint`.

### Why MemStore and PGStore clear acquirer on PointCreated

Both stores preserve prior non-empty `PaymentID` and `Acquirer` values across
`Checkpoint` calls so a late step can't erase an earlier ID. The single
explicit exception is `point == PointCreated`, which clears `Acquirer` when
all unpinned banks returned `ErrAcquirerUnavailable`.

### Don't store 5xx responses

`idempotent` buffers the handler's status and body in `captureWriter` and
calls `Complete` only when `status < 500`. Storing a `503` or `504` as a
completed response would freeze a temporary outage forever for that
`Idempotency-Key`. Leaving it incomplete and calling `Release` lets the
client's retry resume with the same key.

### Isolating Redis tests without separate instances

Postgres `testdb` clones a template database per test in ~10ms. Redis has
no per-test database clone, and `FLUSHDB` inside parallel tests wipes other
tests' keys. `testredis.Prefix(t)` hands each test a random `t_<rand>:` key
prefix so parallel tests can share one Redis server (or one container)
without interfering with each other.

---

## S3–S5 · Build {#s3-s5-build}

About 60 minutes: one session per step below.

### Start

```sh
cd ~/code/payd
"$COURSE/scripts/sync-tests.sh" 11 . internal/storetest internal/testredis deploy cmd/payd api
go get github.com/redis/go-redis/v9@v9.24.1 github.com/testcontainers/testcontainers-go/modules/redis@v0.45.0
go test ./...   # migrations, idempotency, pgstore, merchant and httpapi need today's code
```

The extra paths are provided in full: `internal/storetest` (adds
`storetest.Idempotency`), `internal/testredis` (`TEST_REDIS_URL` or
`redis:8.12.0-alpine` on Podman), `deploy/dev-deps.yaml` (adds Redis on
`127.0.0.1:56379`), `cmd/payd/main.go` (reads `PAYD_REDIS_URL` and wires
`idempotency.Store`) and `api/openapi.yaml` (`Idempotency-Key` required on
writes; `409`/`422`/`504`). If Day 10 isn't finished,
`"$COURSE/scripts/checkpoint.sh" 10 .` replaces your code with the Day 10
solution. Commit first: it overwrites files.

### The API to implement

```go
// internal/idempotency
var ErrInFlight, ErrKeyMismatch, ErrNotFound, ErrInvalidKey error

const (
    MaxKeyBytes        = 255
    DefaultLockTimeout = 30 * time.Second
)

type Point string

const (
    PointStarted     Point = "started"
    PointCreated     Point = "created"
    PointAuthorizing Point = "authorizing"
    PointAuthorized  Point = "authorized"
    PointCompleted   Point = "completed"
)

type Response struct {
    Status   int
    Location string
    Body     []byte
}

type Record struct {
    MerchantID    string
    Key           string
    Fingerprint   [32]byte
    RecoveryPoint Point
    PaymentID     string
    Acquirer      string
    Response      *Response
    InFlight      bool
    LockedAt      time.Time
    CreatedAt     time.Time
    UpdatedAt     time.Time
}

type Config struct {
    LockTimeout time.Duration
    Now         func() time.Time
}

func Fingerprint(method, path string, body []byte) [32]byte

type Store interface {
    Acquire(ctx context.Context, merchantID, key string, fp [32]byte) (Record, bool, error)
    Checkpoint(ctx context.Context, merchantID, key string, point Point, paymentID, acquirer string) error
    Complete(ctx context.Context, merchantID, key string, resp Response) error
    Release(ctx context.Context, merchantID, key string) error
}

type MemStore struct{ /* unexported fields */ }
func NewMemStore(cfg ...Config) *MemStore

// internal/pgstore
type Idempotency struct{ /* unexported fields */ }
func NewIdempotency(pool *pgxpool.Pool, cfg ...idempotency.Config) *Idempotency

// internal/payment (additions)
type CreateRequest struct {
    // ... existing fields ...
    PaymentID string
    Acquirer  string
}
type RecoveryFunc func(ctx context.Context, point, paymentID, acquirer string)
func WithRecovery(ctx context.Context, fn RecoveryFunc) context.Context
func WithPayoutID(ctx context.Context, id string) context.Context
func ReportAcquirer(ctx context.Context, paymentID, acquirer string)

// internal/merchant
type RedisConfig struct {
    TTL    time.Duration
    Jitter time.Duration
    Prefix string // defaults to "payd:merchant:"
    Logger *slog.Logger
}
type RedisSource struct{ /* unexported fields */ }
func NewRedisSource(rdb redis.UniversalClient, next Source, cfg RedisConfig) *RedisSource
func (s *RedisSource) ByID(ctx context.Context, id ID) (Merchant, error)
func (s *RedisSource) ByKeyHash(ctx context.Context, hash [32]byte) (Merchant, error)
func (s *RedisSource) Invalidate(ctx context.Context, m Merchant) error
func JitterTTL(base, jitter time.Duration) time.Duration
```

Rules the tests check:

- **`storetest.Idempotency`** (against `idempotency.MemStore` and
  `pgstore.Idempotency`). `Acquire` creates `PointStarted` with
  `InFlight: true`. A concurrent `Acquire` with the same key and
  fingerprint fails with `ErrInFlight`; a different fingerprint fails with
  `ErrKeyMismatch`, both before and after `Complete`. Keys are scoped by
  `merchantID`. After `Complete`, `Acquire` returns `replayed = true` with
  the stored `Status`, `Location` and `Body`. `Checkpoint` + `Release` let
  the next `Acquire` resume with `RecoveryPoint`, `PaymentID` and
  `Acquirer`. After `LockTimeout`, a stale in-flight lock is taken over and
  resumes. Twenty concurrent `Acquire` calls: 1 wins, 19 get `ErrInFlight`.
- **`migrations`.** `Up` and 8 concurrent `Up` calls apply
  `[0001_ledger 0002_payments 0003_idempotency]`.
- **`httpapi` idempotency.** Missing `Idempotency-Key` on `POST` returns
  `400`. Replaying a `POST /v1/payments` returns the exact `201`, `Location`
  and JSON body while charging the bank once; reusing the key with a
  different body returns `422` `idempotency-mismatch`; a concurrent
  in-flight duplicate returns `409` `idempotency-in-flight`. A `504`
  timeout on `a1` pins `a1`, so retry hits `a1` (`a2` untouched, 1 charge,
  1 payment row). A simulated crash locked at `PointAuthorizing` returns
  `409` before `LockTimeout` and resumes `pay_crashed_1` on `a1` to `201
  captured` after expiry.
- **`merchant` Redis.** `JitterTTL` returns `[base, base+jitter)`. When
  Redis is unreachable, `RedisSource` falls back to `next` instead of
  failing auth. Against real Redis (`TEST_REDIS_URL` or `-tags=integration`),
  the second lookup hits Redis without querying `next`, sets a jittered TTL
  in `(0, 70s]`, and `Invalidate` drops the old key after rotation.

### S3 · Idempotency store and migration {#s3-idempotency-store-and-migration}

Write `migrations/0003_idempotency.sql` (`idempotency_keys` table),
`internal/idempotency/idempotency.go` and `memstore.go`, and
`internal/pgstore/idempotency.go`.

```sh
go test -race ./migrations ./internal/idempotency ./internal/pgstore
```

### S4 · Recovery points and HTTP replay {#s4-recovery-points-and-http-replay}

Update `internal/payment/service.go` (`PaymentID`, `Acquirer`,
`WithRecovery`, `WithPayoutID`, `ReportAcquirer`, resume paths in `Create`
and `Payout`), `internal/acquirer/router.go` (`ReportAcquirer` before
`b.Client.Authorize`), and `internal/httpapi/api.go` and `problem.go`
(`idempotent` wrapper, `409`/`422` mappings).

```sh
go test -race ./internal/payment ./internal/acquirer ./internal/httpapi
```

### S5 · Redis merchant cache {#s5-redis-merchant-cache}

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
        --8<-- "solutions/day11/internal/storetest/idempotency.go"
        ```

    === "httpapi/idempotency_test.go"

        ```go
        --8<-- "solutions/day11/internal/httpapi/idempotency_test.go"
        ```

    === "merchant/redis_test.go"

        ```go
        --8<-- "solutions/day11/internal/merchant/redis_test.go"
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
        --8<-- "solutions/day11/migrations/0003_idempotency.sql"
        ```

    === "idempotency.go"

        ```go
        --8<-- "solutions/day11/internal/idempotency/idempotency.go"
        ```

    === "memstore.go"

        ```go
        --8<-- "solutions/day11/internal/idempotency/memstore.go"
        ```

    === "pgstore/idempotency.go"

        ```go
        --8<-- "solutions/day11/internal/pgstore/idempotency.go"
        ```

    === "payment/service.go"

        ```go
        --8<-- "solutions/day11/internal/payment/service.go"
        ```

    === "httpapi/api.go"

        ```go
        --8<-- "solutions/day11/internal/httpapi/api.go"
        ```

    === "merchant/redis.go"

        ```go
        --8<-- "solutions/day11/internal/merchant/redis.go"
        ```

Commit when it's green:

```sh
git add -A && git commit -m "Day 11: idempotency keys with recovery points, Redis L2 cache"
```

---

## S6 · Drill {#s6-drill}

20 minutes. Set the timer, answer out loud as if to an interviewer (aim
for 3–4 minutes), then open the model answer and compare.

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
