# Day 32 · Idempotency keys

Retries at the client and network layer keep payments from failing on a
blip. They also create the opposite risk: charging a customer twice when the
first request succeeded and only the response was lost. Today you close that
gap from the outside in. Writes require an `Idempotency-Key`, stored in Postgres with:

- a request fingerprint
- a lock for in-flight duplicates (`409`)
- a mismatch check (`422`)
- durable recovery points that remember which payment ID and which bank an interrupted attempt reached.

Then you put Redis in front of merchant lookups as a cache-aside L2 with TTL
jitter.

| | Session | What you do |
|---|---|---|
| S1 | [Learn](#s1-learn) | Why bank-side keys aren't enough. Fingerprinting and status codes. Don't store 5xx responses. Stale locks after a process crash |
| S2 | [Build](#s2-build) | Idempotency store and migration |
| S3 | [Finish and explain](#s3-finish-and-explain) | Get today's tests green, then answer one question out loud |

**By the end of today** the idempotency store and its migration are green, and you can explain what an idempotency key guarantees.

| C++ you know | Go you'll use today |
|---|---|
| Middleware checking a `std::unordered_map` of request keys | `idempotency.Store`: `Acquire`, `Checkpoint`, `Complete`, `Release` |
| `std::atomic_flag` lease with a timeout | `(merchant_id, key)` row with `in_flight` + `locked_at` + `DefaultLockTimeout` |
| hiredis / redis++ client | `github.com/redis/go-redis/v9` (`redis.UniversalClient`) |
| Decorator pattern around a repository | `merchant.NewRedisSource(rdb, next, cfg)` implementing `merchant.Source` |

---

## S1 · Learn {#s1-learn}

20 minutes. Read, and run the snippets that look surprising.

### Why bank-side keys aren't enough

<div class="illo" data-illo="idem-comic"></div>

An idempotency key turns a client's retry into a replay of the first
response instead of a second payment.

??? info "What's happening"
    On Day 25 you gave `Acquirer.Authorize` an `IdempotencyKey` derived from
    the request key. That stops the bank from charging twice *if* `payd`
    sends the exact same `PaymentID` and key to the exact same bank. Without
    a durable key table at `payd`'s edge, a client retry after a `504` or a
    process crash runs `Service.Create` from scratch. That means a new
    `pay_` ID, a second row in Postgres, and possibly a second bank, `a2`,
    if `a1`'s breaker tripped.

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
null bytes (`0x00`) with SHA-256. Storing the body hash rather than the raw
payload keeps card tokens and arbitrary request bodies out of the key table.
And it compares in fixed space.

| Outcome of `Acquire` | HTTP status | Why |
|---|---|---|
| Key used with a different method, path or body | `422` (`idempotency-mismatch`) | Prevents silent reuse of a client's stale key for a different charge |
| Same request, first attempt still running | `409` (`idempotency-in-flight`) | Stops two parallel retries from racing each other. Client retries shortly |
| Same request, first attempt finished (`< 500`) | Stored `200`/`201`/`4xx` | Replays `Location` and body verbatim without touching the service or bank |
| Same request, first attempt returned `5xx` or crashed | Resumes | `Release` (on `5xx`) or lock expiry (on crash) frees the key to resume |

From today on, `Idempotency-Key` is **mandatory** on every write endpoint
(`POST /v1/payments`, `/capture`, `/void`, `/refunds`, `/payouts`). Missing
or overlong (`> 255` bytes) headers return `400`.

### Don't store 5xx responses

`idempotent` buffers the handler's status and body in `captureWriter` and
calls `Complete` only when `status < 500`. Storing a `503` or `504` as a
completed response would freeze a temporary outage forever for that
`Idempotency-Key`. Leaving it incomplete and calling `Release` lets the
client's retry resume with the same key.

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

---

## S2 · Build {#s2-build}

20 minutes.

### Start

```sh
cd ~/code/payd
course sync 32 . internal/storetest internal/testredis deploy cmd/payd api
go get github.com/redis/go-redis/v9@v9.24.1 github.com/testcontainers/testcontainers-go/modules/redis@v0.45.0
go test ./...   # migrations, idempotency, pgstore, merchant and httpapi need today's code
```

The extra paths are provided in full: `internal/storetest` (adds
`storetest.Idempotency`), `internal/testredis` (`TEST_REDIS_URL` or
`redis:8.12.0-alpine` on Podman), `deploy/dev-deps.yaml` (adds Redis on
`127.0.0.1:56379`), `cmd/payd/main.go` (reads `PAYD_REDIS_URL` and wires
`idempotency.Store`) and `api/openapi.yaml` (`Idempotency-Key` required on
writes. `409`/`422`/`504`). If Day 31 isn't finished,
`course checkpoint 31 .` replaces your code with the Day 31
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
  fingerprint fails with `ErrInFlight`. A different fingerprint fails with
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
  and JSON body while charging the bank once. Reusing the key with a
  different body returns `422` `idempotency-mismatch`. A concurrent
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

### Idempotency store and migration {#s3-idempotency-store-and-migration}

Write `migrations/0003_idempotency.sql` (`idempotency_keys` table),
`internal/idempotency/idempotency.go` and `memstore.go`, and
`internal/pgstore/idempotency.go`.

```sh
go test -race ./migrations ./internal/idempotency ./internal/pgstore
```

---

## S3 · Finish and explain {#s3-finish-and-explain}

20 minutes.

Finish today's build step until its tests pass. Then answer the question out loud, as you would to a colleague or an interviewer. Take three or four minutes, then open the model answer to compare.

> A client retries `POST /payments` after a timeout. How does an idempotency key make that safe?

??? note "Model answer"
    1. **The client sends a unique key** with the request. The server stores the key with a fingerprint of the request and, once done, the response.
    2. **A retry with the same key** returns the stored response instead of charging again. The same key with a different body is rejected.
    3. **While the first attempt is in flight,** the key is locked, so a concurrent retry gets a conflict rather than a second charge. A lock left by a crash must expire.
    4. **Don't store 5xx responses:** a server failure should stay retryable.

## Wrap-up

Next: [Day 33 · Recovery points](day-33.md), which carries on from here.
