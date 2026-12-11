# Day 29 · Isolation and optimistic locking

Today the in-memory ledger learns overdraft rules and version numbers. And a
contract pins down the store's behaviour, which Postgres will have to pass
too.

| | Session | What you do |
|---|---|---|
| S1 | [Learn](#s1-learn) | Isolation levels. Optimistic or pessimistic. The lost update. A contract written as tests |
| S2 | [Build](#s2-build) | Overdrafts, versions and payouts in memory |
| S3 | [Finish and explain](#s3-finish-and-explain) | Get today's tests green, then answer one question out loud |

**By the end of today** overdrafts, versions and payouts work in memory, and you can explain the lost update.

---

## S1 · Learn {#s1-learn}

20 minutes. Read, and run the snippets that look surprising.

### Isolation levels

| Level | What Postgres does | What can still go wrong |
|---|---|---|
| `READ COMMITTED` (the default) | Each statement sees what was committed before it started | Read-modify-write code loses updates unless it locks or writes conditionally |
| `REPEATABLE READ` | One snapshot for the whole transaction. Updating a row someone modified since fails with `40001` | Write skew: two transactions read overlapping data and write different rows |
| `SERIALIZABLE` | Snapshot isolation plus SSI, which tracks read/write dependencies and aborts with `40001` when no serial order could explain the result | Nothing anomalous, but aborts are part of normal operation and you must retry |

`READ UNCOMMITTED` behaves like `READ COMMITTED` in Postgres: there are no
dirty reads at any level. In pgx you ask for a level with
`pgx.TxOptions{IsoLevel: pgx.Serializable}`. The closest C++ picture of
`SERIALIZABLE` is a compare-and-swap loop around a whole transaction: run
optimistically, validate at the end, start over on conflict.

### Optimistic or pessimistic

A payment's state changes around a bank call that can take seconds. Holding
a row lock (and a pooled connection) across it wastes both. So payments use
a version column instead: read without locking, and write only if nobody
else has.

=== "C++"

    ```cpp
    struct State { std::int64_t version; Payment p; };
    std::atomic<std::shared_ptr<const State>> cur;  // C++20

    auto seen = cur.load();
    auto next = std::make_shared<const State>(State{seen->version + 1, refunded(seen->p)});
    if (!cur.compare_exchange_strong(seen, next)) {
        // another writer won: re-read and decide again
    }
    ```

=== "Go"

    ```go
    tag, err := r.pool.Exec(ctx, `UPDATE payments SET refunded = $3, ..., version = version + 1
        WHERE id = $1 AND version = $2`, p.ID, p.Version, p.Refunded.Minor() /* , ... */)
    if err == nil && tag.RowsAffected() == 0 {
        // missing, or another writer won: one more query tells which
    }
    ```

| | Pessimistic: `FOR UPDATE` | Optimistic: a version column |
|---|---|---|
| Lock held | From the `SELECT` to `COMMIT` | None |
| On conflict | The second writer waits, then reads the committed value | The second writer gets `ErrConflict` and must re-read |
| Suits | Hot rows and short transactions | Rows rarely written at once, or a read-modify-write across a slow step |
| In `payd` | `accounts`, in `Ledger.Post` | `payments`, in `Payments.Update` |

### The lost update

<div class="illo" data-illo="lost-update"></div>

Two transactions that read, check and then write an absolute value can both
pass the check. Then one update is lost. Lock the row before reading, or
write conditionally.

??? info "What's happening"
    Here is a read-check-write under `READ COMMITTED` with no lock. Two payouts
    of 60 race for a balance of 100:

    ```text
    T1: SELECT balance        -> 100       T2: SELECT balance        -> 100
    T1: 60 <= 100, UPDATE balance = 40     T2: 60 <= 100, UPDATE balance = 40  (waits for T1's row lock)
    T1: COMMIT                             T2: (resumes) COMMIT
    ```

    The balance is 40 and 120 left the account. Being inside a transaction
    didn't help: each transaction wrote an absolute value computed from a read
    that was stale by the time it wrote. Three fixes, all in today's drill:

    - **Lock before reading.** `SELECT ... FOR UPDATE` makes T2's read wait for
      T1's commit, and T2 then sees 40 and refuses.
    - **Write conditionally and relatively.**
      `UPDATE accounts SET balance = balance - 60 WHERE id = $1 AND balance >= 60`,
      then check `RowsAffected`. One statement, no explicit lock.
    - **Run at `SERIALIZABLE`.** T2 gets `40001`, retries from the start, reads
      40 and refuses.

!!! info "Internals"
    Why does T2's `FOR UPDATE` see 40 when its statement started before T1
    committed? Under `READ COMMITTED`, an `UPDATE`, `DELETE` or `SELECT ...
    FOR UPDATE` can wait for a row that another transaction is changing.
    When that transaction commits, Postgres re-evaluates the `WHERE` clause
    against the new row version, and carries on with it. Under `REPEATABLE
    READ` and `SERIALIZABLE` the same situation is a `40001` instead,
    because the new version isn't in the transaction's snapshot.

### A contract written as tests

`internal/storetest` is an ordinary package, not a `_test.go` file, because
test files can't be imported from other packages. It exports
`Ledger(t, newStore)` and `Payments(t, newRepo)`, and each implementation's
tests call them with a factory:

=== "C++"

    ```cpp
    template <typename T> class StoreTest : public ::testing::Test { protected: T store; };
    using Stores = ::testing::Types<MemStore, PgStore>;
    TYPED_TEST_SUITE(StoreTest, Stores);
    TYPED_TEST(StoreTest, ConcurrentDebitsNeverOverdraw) { /* this->store ... */ }
    ```

=== "Go"

    ```go
    func TestMemStoreConformance(t *testing.T) { // internal/ledger
        storetest.Ledger(t, func(*testing.T) ledger.Store { return ledger.NewMemStore() })
    }

    func TestLedgerConformance(t *testing.T) { // internal/pgstore
        storetest.Ledger(t, func(t *testing.T) ledger.Store { return pgstore.NewLedger(testdb.New(t)) })
    }
    ```

The factory runs once per subtest, so each case starts from an empty store:
a fresh `MemStore`, or a fresh database. "Passes in memory" and "passes in
Postgres" now mean the same thing, and a fake that drifts from the real
store fails the same tests.

---

---

## S2 · Build {#s2-build}

20 minutes.

You synced the tests for this stretch on [Day 28](day-28.md#s2-build). If Day 28 isn't green yet, finish it first.

### The API to implement

```go
// internal/ledger
func (t AccountType) Valid() bool       // was valid(): pgstore needs it
func (t AccountType) DebitNormal() bool // Asset and Expense
func (t AccountType) Overdraws(before, after money.Amount) bool

type Entry struct {
    ID          string
    Description string
    Postings    []Posting
    CreatedAt   time.Time
    NoOverdraft []AccountID // new: accounts this entry must not overdraw
}

var ErrInsufficientFunds = errors.New("ledger: insufficient funds")

// internal/payment
type Payment struct {
    // ... the Day 7-9 fields, unchanged
    Version int64 // owned by the Repository: Create sets 1, each Update adds 1
}

var ErrExists, ErrConflict error // Create of a duplicate ID; Update that lost a race

type Payout struct {
    ID         string // "po_" + UUIDv7; also the ledger entry's ID
    MerchantID string
    Amount     money.Amount
    CreatedAt  time.Time
}

func (s *Service) Payout(ctx context.Context, merchantID string, amount money.Amount) (*Payout, error)
func PayoutsAccount(c money.Currency) ledger.AccountID // "payouts:in-flight:JPY"

// migrations
func FS() fs.FS
func Up(ctx context.Context, pool *pgxpool.Pool) ([]string, error) // the embedded files
func Apply(ctx context.Context, pool *pgxpool.Pool, fsys fs.FS) ([]string, error)

// internal/pgstore
type Config struct {
    MaxConns, MinConns               int32
    MaxConnLifetime, MaxConnIdleTime time.Duration
    StatementTimeout                 time.Duration // statement_timeout
    IdleInTxTimeout                  time.Duration // idle_in_transaction_session_timeout
}

func Open(ctx context.Context, url string, c Config) (*pgxpool.Pool, error)
func InTx(ctx context.Context, pool *pgxpool.Pool, opts pgx.TxOptions, fn func(pgx.Tx) error) error
func Retryable(err error) bool

type Ledger struct{ /* unexported fields */ }   // a ledger.Store
type Payments struct{ /* unexported fields */ } // a payment.Repository

func NewLedger(pool *pgxpool.Pool) *Ledger
func NewPayments(pool *pgxpool.Pool) *Payments

// internal/httpapi
// POST /v1/payouts {"amount": 9000, "currency": "JPY"}
//   201 {"id", "amount", "currency", "created_at"}
//   422 insufficient-funds; payment.ErrConflict anywhere maps to 409 conflict
```

Rules the tests check:

- **Ledger contract** (`storetest.Ledger`, against `MemStore` and
  `pgstore.Ledger`). `CreateAccount` rejects duplicates with
  `ErrAccountExists` and a missing ID, type 99 or a missing currency with
  `ErrInvalidAccount`. `Post` sets the ID and `CreatedAt` and stamps every
  returned posting with the entry ID. A duplicate entry ID fails with
  `ErrEntryExists` and changes nothing. One posting, a zero posting, an
  unbalanced entry, an unknown account and a currency mismatch each fail
  with their sentinel. Each leaves balances and history untouched. `History`
  is newest first, honors the limit, is empty for an idle account and fails
  with `ErrAccountNotFound` for an unknown one.
- **`NoOverdraft`.** A liability wallet at 100 (stored as -100) can spend 60,
  is refused the next 60 with `ErrInsufficientFunds`, and can spend exactly
  what's left. An asset can't go below zero. A deposit into an already
  overdrawn account is allowed.
- **`ConcurrentDebitsNeverOverdraw`.** 50 concurrent debits of 100 against a
  balance of 1000. Exactly 10 succeed and 40 fail with
  `ErrInsufficientFunds`. The balance ends at 0, and it equals the sum of
  the account's history.
- **`OppositeOrderNoDeadlock`.** 16 goroutines, 10 entries each, half
  `a→b` and half `b→a`: no errors, both balances back at 0.
- **Payments contract** (`storetest.Payments`). `Create` sets `Version` to
  1, keeps its own copy, and rejects a duplicate ID with `ErrExists`. `Get`
  hides other merchants' payments behind `ErrNotFound`. `Update` sets
  `Version` to 2 and round-trips every field. A stale `Update` fails with
  `ErrConflict`, leaves the caller's `Version` alone and keeps the first
  writer's refund. `Update` of a missing payment is `ErrNotFound`. Ten
  concurrent updates from one version: one wins, nine conflict.
- **`pgstore`.** With `MaxConns: 2` and both connections held, `Balance`
  under a 100ms deadline returns `DeadlineExceeded` after waiting for it, and
  the pool counts an empty acquire. A hand-interleaved `SERIALIZABLE`
  read-modify-write fails with an error `Retryable` accepts. `InTx` re-runs
  the function from the start (twice, counter at 2) and returns any other
  error after one attempt.
- **`migrations`.** `Up` applies `[0001_ledger 0002_payments]`, then nothing.
  Eight concurrent `Up` calls apply each migration once in total. A run
  whose second file fails leaves neither its first table nor
  `schema_migrations`. `1_init.sql` is rejected before any database access.
- **`httpapi`.** After a ¥10,000 payment (¥9,700 owed after the 3% fee):

    - a ¥9,000 payout is 201 with a `po_` ID
    - ¥701 more is 422 `insufficient-funds`
    - a merchant with no balance gets 422, not 500
    - the balance reads ¥700
    - a zero payout is 400.

  Twenty concurrent ¥1,000 payouts against ¥9,700: 9 paid, 11 refused.

### Overdrafts, versions and payouts in memory {#s3-overdrafts-versions-and-payouts-in-memory}

Start where no database is needed. In `internal/ledger`, export `Valid`,
add `DebitNormal`, `Overdraws`, `Entry.NoOverdraft` and
`ErrInsufficientFunds`, and check `NoOverdraft` in `MemStore` under the
same lock as the write. In `internal/payment`, add `Version`, `ErrExists`
and `ErrConflict`, turn `MemRepository.Update` into a compare-and-swap, and
write `Payout` and `PayoutsAccount`. In `internal/httpapi`, add the route,
the handler and the two error mappings.

`Overdraws(before, after)` refuses a move only if it ends past zero on the
wrong side of the account's normal balance **and** makes things worse. For
a credit-normal account (a liability such as a merchant's payable):

| before | after | Overdraws |
|---|---|---|
| -100 | -40 | false: still owed 40 |
| -40 | +20 | true |
| 0 | +1 | true: a payout from an empty balance |
| +50 | +30 | false: overdrawn, but moving back towards zero |

Payouts set `NoOverdraft` on the merchant's payable. Refunds don't. By the
time `payd` posts a refund, the money has gone back to the customer. A
merchant pushed negative pays it back from future captures.

```sh
go test -race ./internal/ledger ./internal/payment ./internal/httpapi
```

The in-memory `ConcurrentDebitsNeverOverdraw` passes as soon as the check
sits inside `Post`'s critical section. Check the balance with `Balance`
first and `Post` afterwards, and the race detector stays quiet while the
counts come out wrong. It's a check-then-act race with no data race in it.

---

## S3 · Finish and explain {#s3-finish-and-explain}

20 minutes.

Finish today's build step until its tests pass. Then answer the question out loud, as you would to a colleague or an interviewer. Take three or four minutes, then open the model answer to compare.

> What is a lost update, and how do optimistic and pessimistic locking prevent it?

??? note "Model answer"
    1. **Lost update:** two transactions read the same row, both compute a new value, and the second write silently overwrites the first.
    2. **Pessimistic:** lock the row when reading (`SELECT ... FOR UPDATE`), so the second transaction waits. Simple, but holds locks.
    3. **Optimistic:** keep a version column, update `WHERE version = $old`, and retry when no row matched. No waiting, but retries under contention.
    4. **Choose by contention:** optimistic for rare conflicts, pessimistic for hot rows such as one busy account.

## Wrap-up

Next: [Day 30 · Row locks and migrations](day-30.md), which carries on from here.
