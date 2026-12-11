# Day 31 · Retries under SERIALIZABLE

Today payments move into Postgres too, with transactions that retry when Postgres says they must, and `payd` is wired to a real database.

| | Session | What you do |
|---|---|---|
| S1 | [Learn](#s1-learn) | One error aborts the transaction. Retries under SERIALIZABLE. Fewer round trips while holding locks. The gap left for Day 12 |
| S2 | [Build](#s2-build) | Payments, retries and wiring payd |
| S3 | [Finish and explain](#s3-finish-and-explain) | Get today's tests green, then answer one question out loud |

**By the end of today**:

- `go test -race ./...` is green, with the conformance suite running against both the in-memory stores and Postgres.
- 50 concurrent debits of 100 against a balance of 1,000 leave exactly 10 paid.
- `payd` keeps its balances across a restart.
- You can explain row locks, version columns and serializable retries out loud, and when to pick each.

---

## S1 · Learn {#s1-learn}

20 minutes. Read, and run the snippets that look surprising.

### One error aborts the transaction

In Postgres, any error inside a transaction marks it aborted. Every later
statement fails with `25P02` ("current transaction is aborted, commands
ignored until end of transaction block") until you roll back. So "try the
`INSERT`, catch `unique_violation` (`23505`) and carry on" doesn't work
inside a transaction without a savepoint. `ON CONFLICT DO NOTHING` turns the
conflict into "zero rows" instead: `CreateAccount` checks `RowsAffected`,
and `Post`'s entries insert ends in `RETURNING created_at`, so no row back
means `ErrEntryExists`.

### Retries under SERIALIZABLE

`40001` (`serialization_failure`) and `40P01` (`deadlock_detected`) mean the
server rolled the transaction back: nothing happened, and running it again
is safe and likely to work. `InTx` wraps `pgx.BeginTxFunc` in a loop of up
to five attempts, with full jitter. Each wait is random, up to 2, 4, 8 and
then 16 ms. So colliding transactions spread out instead of colliding again.
The conflict can surface at any statement or at `COMMIT`, and `Retryable`
finds the code through wrapping with `errors.AsType[*pgconn.PgError]` (Day
1).

`InTx` re-runs the whole function from `BEGIN`. So the function must have no
effects outside the transaction: no HTTP calls, no channel sends, no
appending to a caller's slice without resetting it.
`TestSerializationFailureIsRetryable` shows the abort deterministically, by
interleaving two transactions by hand. `TestInTxRetriesFromTheStart` checks
that the second attempt reads the committed value: the counter ends at 2,
and the function ran twice.

!!! warning "C++ instinct"
    Retry the transaction, not the statement. Everything the transaction
    read before the failure is stale, exactly like a CAS loop that must
    reload the old value before trying again.

### Fewer round trips while holding locks

Row locks last until `COMMIT`, so every round trip inside the transaction
is time other writers to those accounts spend waiting. `Post` makes four:
`BEGIN`, the `FOR UPDATE` query, one `pgx.Batch` of three statements, and
`COMMIT`. The batch queues the entries insert, the postings insert and the
balance update and sends them together. A `QueryRow` callback reads the
entry's `created_at`, and `SendBatch(...).Close()` returns the first error.
Multi-row writes use `unnest` over arrays (pgx encodes `[]string` as
`text[]` and `[]int64` as `bigint[]`), so an entry with any number of
postings is still one statement. `WITH ORDINALITY ... ORDER BY n` keeps the
postings in entry order for their `seq` values. `History` passes a nil
`*int` for "no limit": `LIMIT NULL` means no limit in Postgres.

### The gap left for Day 35

The ledger post and the payment `Update` are separate writes. Two concurrent
captures of one payment, with different idempotency keys, both read version
3 and both post a capture entry. Only then does one `Update` fail with
`ErrConflict` (HTTP 409). The payment row is right. The ledger has two
captures. Version columns stop lost updates on one row, not inconsistency
between two writes. Day 35 puts the state change, the postings and an outbox
row in one transaction. Until then, say so when someone asks.

---

---

## S2 · Build {#s2-build}

20 minutes.

You synced the tests for this stretch on [Day 28](day-28.md#s2-build). If Day 30 isn't green yet, finish it first.

### Payments, retries and wiring payd {#s5-payments-retries-and-wiring-payd}

Replace the stub with `internal/pgstore/payments.go`:

- `Create` with `ON CONFLICT DO NOTHING` and `Version` set to 1
- `Get` with `merchant_id` in the `WHERE` clause, so the query itself can't return another merchant's row
- `Update` as the version compare-and-swap
- a scan function that parses the status name back with `ParseStatus`.

```sh
go test -race ./...
go mod tidy
golangci-lint run
```

`cmd/payd` is provided. Read `openDB`: the URL comes from
`PAYD_DATABASE_URL`, not a flag, so the password doesn't show up in `ps`.
The pool gets 20 connections, a 30-minute lifetime, a 5s statement timeout
and a 10s idle-in-transaction timeout. And migrations run at startup unless
you pass `-migrate=false`. With the variable unset, `payd` runs on the
in-memory stores as before. Now a smoke test against the dev pod:

```sh
export PAYD_DATABASE_URL='postgres://payd:payd@127.0.0.1:55432/payd?sslmode=disable'
go run ./cmd/payd
```

The log includes
`"msg":"database ready","migrations_applied":["0001_ledger","0002_payments"]`.
In a second terminal:

```sh
KEY='Authorization: Bearer payd_sk_test_dev_m42'
curl -s -H "$KEY" -d '{"amount":10000,"currency":"JPY","source":"tok_ok"}' localhost:8080/v1/payments
curl -s -o /dev/null -w '%{http_code}\n' -H "$KEY" -d '{"amount":9000,"currency":"JPY"}' localhost:8080/v1/payouts  # 201
curl -s -o /dev/null -w '%{http_code}\n' -H "$KEY" -d '{"amount":9000,"currency":"JPY"}' localhost:8080/v1/payouts  # 422
```

Stop `payd` with ++ctrl+c++ and start it again. This time the log says
`"migrations_applied":null` (a nil slice: nothing to apply), and
`curl -s -H "$KEY" localhost:8080/v1/balance` still returns
`{"balances":[{"amount":700,"currency":"JPY"}]}`. The ledger itself:

```sh
podman exec payd-deps-postgres psql -U payd -d payd -c 'SELECT id, balance FROM accounts ORDER BY id'
```

```text
             id             | balance
----------------------------+---------
 acquirer:a1:receivable:JPY |   10000
 merchant:m42:payable:JPY   |    -700
 payouts:in-flight:JPY      |   -9000
 revenue:fees:JPY           |    -300
(4 rows)
```

The bank owes ¥10,000 (an asset, positive). `payd` owes the merchant ¥700,
the bank transfer ¥9,000 and itself ¥300 in fees (credit-normal, negative).
The column sums to zero, as every entry did.

**Read a plan.** In `psql` (`podman exec -it payd-deps-postgres psql -U payd -d payd`):

```sql
EXPLAIN ANALYZE
SELECT entry_id, amount, currency FROM postings
WHERE account_id = 'merchant:m42:payable:JPY' ORDER BY seq DESC LIMIT 20;

SET enable_seqscan = off;  -- this session only: can the index serve it at all?
EXPLAIN ANALYZE
SELECT entry_id, amount, currency FROM postings
WHERE account_id = 'merchant:m42:payable:JPY' ORDER BY seq DESC LIMIT 20;
```

With a handful of rows, reading the whole table and sorting is cheapest, so
the first plan is likely a `Seq Scan` under a `Sort`. That's the planner
being right, not the index being broken. With sequential scans discouraged
you should see `Index Scan using postings_account_seq` with
`Index Cond: (account_id = ...)` and no `Sort` node: the index hands rows
over already in `seq DESC` order, and `Limit` stops early. Then see what the
column order buys:

```sql
BEGIN;
DROP INDEX postings_account_seq;
EXPLAIN SELECT entry_id, amount, currency FROM postings
WHERE account_id = 'merchant:m42:payable:JPY' ORDER BY seq DESC LIMIT 20;
ROLLBACK;  -- DDL is transactional: the index is back
```

Without it, the plan has to read other accounts' postings and filter them
out. That's often a backward scan of the primary key on `seq`, with a
`Filter:` line. On a big table and a quiet account, that reads most of the
table to find 20 rows. `payd`'s writes to `postings` wait until you roll
back.

**Stretch.** Write a variant of `Post` that drops `FOR UPDATE` and runs at
`SERIALIZABLE` through `InTx` instead, and run the conformance suite
against it. Before you run it, predict what 50 writers on one row do to a
five-attempt retry budget, then explain what you see. Or replace the lock
for single-account debits with the conditional `UPDATE` from S2. There are
no course tests for either: the conformance suite is the test.

??? example "Today's tests"

    === "storetest.go"

        ```go
        --8<-- "solutions/day31/internal/storetest/storetest.go"
        ```

    === "pgstore_test.go"

        ```go
        --8<-- "solutions/day31/internal/pgstore/pgstore_test.go"
        ```

    === "migrations_test.go"

        ```go
        --8<-- "solutions/day31/migrations/migrations_test.go"
        ```

    === "payout_test.go"

        ```go
        --8<-- "solutions/day31/internal/httpapi/payout_test.go"
        ```

??? tip "Hint 1: the overdraft check and the payout entry"
    In `MemStore.validate`, after the per-currency sums, loop over
    `e.NoOverdraft` and the pending accounts and refuse when
    `pd.acct.Type.Overdraws(pd.acct.balance, pd.next)`. `validate` runs
    inside `Post`'s `s.mu.Lock()`, so the check and the write can't be
    separated. `Payout` creates the payable and `PayoutsAccount(c)` if
    needed (both `Liability`), then posts `{payable, +amount}` and
    `{payouts, -amount}` with `NoOverdraft: []ledger.AccountID{payable}`.
    `writeError` maps `ledger.ErrInsufficientFunds` to 422 and
    `payment.ErrConflict` to 409.

??? tip "Hint 2: the version compare-and-swap"
    `MemRepository.Create` sets `p.Version = 1` before storing its copy.
    `Update` compares the stored `Version` with `p.Version` under the lock,
    returns `ErrConflict` on a mismatch without touching `p`, and otherwise
    does `p.Version++` and stores `*p`. In Postgres the comparison moves into
    the statement: `version = version + 1` in the `SET`,
    `WHERE id = $1 AND version = $2`. On `RowsAffected() == 0`, run
    `SELECT version FROM payments WHERE id = $1`: `pgx.ErrNoRows` means
    `ErrNotFound`, a row means `ErrConflict`. Bump `p.Version` only after
    success.

??? tip "Hint 3: Post in one transaction"
    Outside the transaction: assign the ID, check the shape, collect the
    account IDs with `slices.Sort` and `slices.Compact`, and build three
    column slices for the postings. Inside `InTx`: the `FOR UPDATE` query
    with `id = ANY($1)`. `len(locked) != len(ids)` means an unknown account.
    Apply the postings to copies of the balances (find accounts with
    `slices.IndexFunc`). Check `NoOverdraft` with `Overdraws(before, after)`.
    Then one `pgx.Batch`: the entries insert with
    `ON CONFLICT (id) DO NOTHING RETURNING created_at`, whose `QueryRow`
    callback turns `pgx.ErrNoRows` into `ErrEntryExists`. The postings insert
    from `unnest($2::text[], $3::bigint[], $4::text[]) WITH ORDINALITY`. And
    `UPDATE accounts SET balance = v.b FROM unnest(...) AS v(id, b)`. Return
    `tx.SendBatch(ctx, b).Close()`.

??? tip "Hint 4: the migration runner"
    `fs.Glob(fsys, "*.sql")`, `slices.Sort`, and check every name against
    `^[0-9]{4}_[a-z0-9_]+\.sql$` before any database call:
    `TestBadFileName` passes a nil pool. Then, inside `pgx.BeginFunc`:
    `SELECT pg_advisory_xact_lock($1)`, `CREATE TABLE IF NOT EXISTS schema_migrations`,
    the done versions with `pgx.CollectRows(rows, pgx.RowTo[string])`, and
    for each file not done, `tx.Exec(ctx, string(sql))` with no arguments
    followed by the version insert. Return `applied` only if the commit
    succeeded.

??? tip "Hint 5: InTx, Retryable and History"
    Loop `for attempt := 1; ; attempt++`, call
    `pgx.BeginTxFunc(ctx, pool, opts, fn)`, and return when the error is nil,
    not `Retryable`, or `attempt == maxAttempts`. Otherwise wait
    `rand.Int64N(int64(time.Millisecond) << attempt)` on a `time.NewTimer`
    in a `select` with `ctx.Done()`. `Retryable` is
    `errors.AsType[*pgconn.PgError](err)` plus a check for `40001` and
    `40P01`. In `History`, no rows can mean an idle account or a missing
    one: one more query (`l.Account`) tells which.

??? success "Reference solution"

    === "migrations.go"

        ```go
        --8<-- "solutions/day31/migrations/migrations.go"
        ```

    === "0001_ledger.sql"

        ```sql
        --8<-- "solutions/day31/migrations/0001_ledger.sql"
        ```

    === "0002_payments.sql"

        ```sql
        --8<-- "solutions/day31/migrations/0002_payments.sql"
        ```

    === "pgstore.go"

        ```go
        --8<-- "solutions/day31/internal/pgstore/pgstore.go"
        ```

    === "pgstore/ledger.go"

        ```go
        --8<-- "solutions/day31/internal/pgstore/ledger.go"
        ```

    === "payments.go"

        ```go
        --8<-- "solutions/day31/internal/pgstore/payments.go"
        ```

    === "ledger/ledger.go"

        ```go
        --8<-- "solutions/day31/internal/ledger/ledger.go"
        ```

    === "memstore.go"

        ```go
        --8<-- "solutions/day31/internal/ledger/memstore.go"
        ```

    === "memrepo.go"

        ```go
        --8<-- "solutions/day31/internal/payment/memrepo.go"
        ```

    === "service.go"

        ```go
        --8<-- "solutions/day31/internal/payment/service.go"
        ```

Commit when it's green:

```sh
git add -A && git commit -m "Day 28: Postgres stores, migrations, conformance suite"
```

---

---

## S3 · Finish and explain {#s3-finish-and-explain}

20 minutes.

Finish today's build step until its tests pass. Then answer the question out loud, as you would to a colleague or an interviewer. Take three or four minutes, then open the model answer to compare.

> Two payout requests for the same merchant arrive at the same moment. Each
> checks the balance and debits it, and the account ends up overdrawn. Why,
> and how do you make it impossible?

??? note "Model answer"
    **What's being tested.** Whether you can name a check-then-act race in a
    database, and know the tools Postgres gives you and their costs. And
    whether you prove a fix with a test, rather than asserting it.

    **Senior-level outline.**

    1. **The race.** Read, check, write. Both requests read 100, both pass
       `60 <= 100`, both write. A transaction alone doesn't stop it: under
       `READ COMMITTED` each statement sees the latest committed data, and
       nothing makes the second read wait for the first write. An
       application-level mutex doesn't either once there are two replicas.
    2. **Pessimistic row lock.** `SELECT ... FOR UPDATE` on the account row,
       check, write, commit. The second request waits, then reads the
       committed balance and refuses. For entries touching several accounts,
       lock in one global order (`WHERE id = ANY($1) ORDER BY id FOR UPDATE`)
       so opposite transfers queue instead of deadlocking. Keep the
       transaction short: no network calls while holding the lock.
    3. **Atomic conditional update.**
       `UPDATE accounts SET balance = balance - $1 WHERE id = $2 AND balance >= $1`,
       and `RowsAffected() == 0` means insufficient funds. One statement, no
       separate read. Postgres re-checks the `WHERE` after waiting for a
       concurrent writer. Ideal for a single-account debit. Multi-account
       entries still need a lock order.
    4. **`SERIALIZABLE` with retries.** Write the naive code and let SSI
       abort one transaction with `40001`. Retry the whole transaction with
       jittered backoff and a bounded attempt count, and keep its body free of
       side effects. It shines when the invariant spans rows no single lock
       covers (write skew), and it costs retries on hot rows.
    5. **A constraint as a backstop.** A `CHECK` on the balance column (sign
       per account type, or a non-negative available balance) makes a bug
       fail loudly instead of committing an overdraft. It turns a race into
       an error, not a correct decision, so it complements the lock.
    6. **Retries and duplicates.** Locking stops two different debits from
       overspending. It doesn't stop one debit being applied twice when the
       client retries after a timeout. That's an idempotency key (Day 32).
    7. **Prove it.** A concurrent test against the real database: 50
       goroutines debit 100 from 1000, and exactly 10 succeed, 40 are
       refused, the balance is 0 and it equals the sum of the postings. Run
       it under `-race`, remove `FOR UPDATE` once to watch it fail, and run
       the same suite against the in-memory fake so the two can't drift.

    **Follow-ups to expect.**

    - *"Which would you pick?"* `FOR UPDATE` for a hot balance: predictable,
      no retries, waits are short if the transaction is. `SERIALIZABLE` when
      the rule spans many rows, such as "a merchant's payouts today stay
      under a limit".
    - *"What about deadlocks?"* A global lock order prevents them. Postgres
      detects the rest after `deadlock_timeout` and aborts one with `40P01`,
      which is retryable.
    - *"What does `REPEATABLE READ` do here?"* The second writer fails with
      `40001` instead of waiting and re-reading. Write skew still gets
      through.
    - *"One merchant gets all the traffic. Now what?"* Every debit
      serializes on one row, so throughput is about one over the lock hold
      time. Shorten it (one batched round trip, no network calls inside), or
      split the balance into several sub-accounts and debit any one with
      funds.
    - *"Why not check the balance in the application first?"* It's the same
      race. A pre-check is fine as a fast rejection, never as the guard.

    **C++ comparison worth saying.** It's `if (balance >= x) balance -= x;`
    on shared memory without a mutex. `FOR UPDATE` is a mutex per row, held
    until commit, with the lock order you'd use for `std::mutex`es. The
    conditional `UPDATE` is a guarded `compare_exchange` loop that the
    database runs for you, and `SERIALIZABLE` is optimistic concurrency with
    retries. The difference is where the lock lives: in the database, shared
    by every process and replica, which a `std::mutex` or `sync.Mutex` can
    never be.

    **Where it comes up.** It's the row-locking and isolation part of the
    "Databases and caching" pillar and the connection-pool item on the
    [interview checklist](../interview/index.md), and the core of any wallet
    or ledger design round. Money Forward and PayPay put this day first in
    their priorities on [target companies](../interview/companies.md), and
    HungerStation's listing names isolation levels and indexing outright.

---

## Wrap-up

**Interview checklist items covered today:**

- connection pools and context-aware queries: `database/sql` pool settings and their pgxpool equivalents, and what exhaustion looks like
- the isolation levels, row locking and indexes from the "Databases and caching" pillar.

See the [interview checklist](../interview/index.md).

**Further reading** (all free and official):

- PostgreSQL:
  [transaction isolation](https://www.postgresql.org/docs/current/transaction-iso.html),
  [explicit locking](https://www.postgresql.org/docs/current/explicit-locking.html)
  (row locks, deadlocks and advisory locks),
  [the locking clause of `SELECT`](https://www.postgresql.org/docs/current/sql-select.html#SQL-FOR-UPDATE-SHARE),
  [using `EXPLAIN`](https://www.postgresql.org/docs/current/using-explain.html),
  [multicolumn indexes](https://www.postgresql.org/docs/current/indexes-multicolumn.html),
  [template databases](https://www.postgresql.org/docs/current/manage-ag-templatedbs.html)
  and [advisory lock functions](https://www.postgresql.org/docs/current/functions-admin.html#FUNCTIONS-ADVISORY-LOCKS)
- [`pgx` v5 package docs](https://pkg.go.dev/github.com/jackc/pgx/v5) and
  [`pgxpool`](https://pkg.go.dev/github.com/jackc/pgx/v5/pgxpool)
- [Accessing relational databases](https://go.dev/doc/database/) in the Go
  docs, especially
  [managing connections](https://go.dev/doc/database/manage-connections),
  [executing transactions](https://go.dev/doc/database/execute-transactions)
  and [avoiding SQL injection](https://go.dev/doc/database/sql-injection)
- [Using Podman with testcontainers-go](https://golang.testcontainers.org/system_requirements/using_podman/)

**New rows for the [C++ → Go reference](../reference/index.md):** libpqxx →
pgx. A hand-rolled connection pool → `pgxpool`. `pqxx::work` →
`pgx.BeginFunc` (commit on `nil`, roll back otherwise). `std::scoped_lock`
over several mutexes → `ORDER BY id FOR UPDATE`. `compare_exchange` on a
version → `UPDATE ... WHERE version = $2`. GoogleTest typed tests → a
conformance function taking a factory. Embedding files with a build step →
`//go:embed`.
