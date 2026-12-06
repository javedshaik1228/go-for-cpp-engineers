# Day 10 · Postgres with pgx

Until today `payd` forgets everything when it stops. Today the ledger and
the payments move into Postgres, behind the interfaces they've had since
Day 3. A shared conformance suite runs one contract against the in-memory
stores and the Postgres ones, including the test a payments ledger lives or
dies by: fifty debits racing for one balance. Along the way you meet pgx and
its pool, isolation levels, row locks and version columns, migrations,
composite indexes and `EXPLAIN`, and throwaway databases on Podman.

| | Session | What you do |
|---|---|---|
| S1 | [Concepts](#s1-concepts) | pgx, pgxpool and `database/sql`, transactions, isolation levels, row locks, optimistic versions, composite indexes, a contract as tests |
| S2 | [Internals and gotchas](#s2-internals-and-gotchas) | The lost update, lock order and collations, aborted transactions, unclosed rows, pool sizing, retries, migrations |
| S3 | [Build: overdrafts, versions and payouts](#s3-overdrafts-versions-and-payouts-in-memory) | `NoOverdraft`, `Payment.Version`, `Service.Payout` and `POST /v1/payouts`, in memory against the suite |
| S4 | [Build: migrations and the Postgres ledger](#s4-migrations-and-the-postgres-ledger) | `migrations`, `pgstore.Ledger`, then break it on purpose |
| S5 | [Build: payments, retries and wiring](#s5-payments-retries-and-wiring-payd) | `pgstore.Payments`, `InTx`, `payd` on Postgres, `EXPLAIN` |
| S6 | [Drill](#s6-drill) | Two concurrent debits overdraw an account, out loud |

**By the end of today** `go test -race ./...` is green with the conformance
suite running against both the in-memory stores and Postgres, 50 concurrent
debits of 100 against a balance of 1,000 leave exactly 10 paid, `payd` keeps its
balances across a restart, and you can explain row locks, version columns
and serializable retries out loud, with when to pick each.

| C++ you know | Go you'll use today |
|---|---|
| libpq, libpqxx | `github.com/jackc/pgx/v5` |
| A connection pool class you wrote or vendored | `pgxpool.Pool` |
| `pqxx::work`: commit explicitly, roll back in the destructor | `pgx.BeginFunc`, `pgx.BeginTxFunc`: commit on `nil`, roll back otherwise |
| `std::scoped_lock(m1, m2)`, or a global lock order | `WHERE id = ANY($1) ORDER BY id FOR UPDATE` |
| `compare_exchange_strong` on a versioned state | `UPDATE ... WHERE id = $1 AND version = $2`, then `RowsAffected` |
| GoogleTest typed tests (`TYPED_TEST_SUITE`) | `storetest.Ledger(t, newStore)`, called once per implementation |
| A CMake step that turns `.sql` files into a generated header | `//go:embed *.sql` |

---

## S1 · Concepts {#s1-concepts}

20 minutes. Read, and run the snippets that look surprising.

### pgx, pgxpool and database/sql

The standard library's `database/sql` is a driver-agnostic API with a pool
built in. pgx is a Postgres driver that can sit under it (`pgx/v5/stdlib`)
or be used directly. `payd` uses it directly: native Postgres types (arrays,
`timestamptz`), batches, `COPY`, and `pgxpool`, a pool built for Postgres.
The price is code tied to Postgres, and `payd`'s SQL is Postgres anyway
(`FOR UPDATE`, `unnest`, advisory locks).

=== "C++"

    ```cpp
    pqxx::connection conn{url};  // one connection: a pool is yours to write
    pqxx::work tx{conn};         // BEGIN
    auto row = tx.exec_params1("SELECT currency, balance FROM accounts WHERE id = $1", id);
    auto balance = row[1].as<std::int64_t>();
    tx.commit();                 // without it, ~work() rolls back
    ```

=== "Go"

    ```go
    pool, err := pgxpool.New(ctx, url) // safe for concurrent use; connects in the background
    if err != nil {
        return err
    }
    defer pool.Close()

    var code string
    var minor int64
    err = pool.QueryRow(ctx, "SELECT currency, balance FROM accounts WHERE id = $1", id).Scan(&code, &minor)
    if errors.Is(err, pgx.ErrNoRows) {
        return ledger.ErrAccountNotFound
    }
    ```

`pgxpool.New` doesn't report connection errors (it doesn't wait for a
connection), which is why `pgstore.Open` pings before returning. The other
two calls you'll use all day:

```go
rows, _ := tx.Query(ctx, "SELECT version FROM schema_migrations")
done, err := pgx.CollectRows(rows, pgx.RowTo[string]) // closes rows; Query's error surfaces here

tag, err := pool.Exec(ctx, `INSERT INTO accounts (id, type, currency) VALUES ($1, $2, $3)
    ON CONFLICT (id) DO NOTHING`, a.ID, a.Type, a.Currency.Code())
if err == nil && tag.RowsAffected() == 0 {
    // it was already there
}
```

Values always travel as `$1`, `$2` parameters, never by string
concatenation. Identifiers can't be parameters, so `testdb` quotes database
names with `pgx.Identifier{name}.Sanitize()`.

The same read through `database/sql`, which is what most Go codebases you'll
review use:

```go
db, err := sql.Open("pgx", url) // driver from pgx/v5/stdlib; no connection yet
db.SetMaxOpenConns(20)
db.SetMaxIdleConns(20)
db.SetConnMaxLifetime(30 * time.Minute)
db.SetConnMaxIdleTime(5 * time.Minute)

rows, err := db.QueryContext(ctx, "SELECT entry_id, amount FROM postings WHERE account_id = $1", id)
if err != nil {
    return nil, err
}
defer rows.Close() // forget it and the connection never goes back to the pool
var out []Posting
for rows.Next() {
    var p Posting
    if err := rows.Scan(&p.EntryID, &p.Minor); err != nil {
        return nil, err
    }
    out = append(out, p)
}
return out, rows.Err() // the error that ended the loop early, if any
```

| | `pgxpool` | `database/sql` |
|---|---|---|
| Connection cap | `MaxConns`; default 4 or the CPU count, whichever is larger | `SetMaxOpenConns`; default unlimited |
| Idle connections | `MinConns`, `MaxConnIdleTime` (default 30 minutes) | `SetMaxIdleConns` (default 2), `SetConnMaxIdleTime` |
| Recycling | `MaxConnLifetime` (default 1 hour) | `SetConnMaxLifetime` (default never) |
| Reading many rows | `pgx.CollectRows` closes for you | `Next`, `Scan`, `Close`, `Err` by hand |
| Transactions | `pgx.BeginFunc`, `pgx.BeginTxFunc` | `BeginTx`, `defer tx.Rollback()`, `tx.Commit()` |
| No row | `pgx.ErrNoRows` | `sql.ErrNoRows` |

`.golangci.yml` turns on `rowserrcheck` and `sqlclosecheck`, which report a
missing `rows.Err()` and `rows.Close()`, and `noctx`, which reports queries
without a context.

### Transactions

A transaction is pinned to one connection, so everything inside it goes
through `tx`, never `pool`. A `pool.Exec` inside the function runs on
another connection, outside the transaction. One of today's tests does that
on purpose to play a concurrent writer.

```go
err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
    if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", lockKey); err != nil {
        return err // rolled back
    }
    // ...
    return nil // committed; a failed COMMIT comes back as BeginFunc's error
})
```

`BeginFunc` is `pqxx::work` turned inside out: it commits when the function
returns `nil` and rolls back otherwise, from a `defer`, so a panic rolls back
too. `BeginTxFunc` takes `pgx.TxOptions`; the zero value means the server's
default isolation level. In `database/sql` you write the pattern yourself:
`tx, err := db.BeginTx(ctx, nil)`, `defer tx.Rollback()`, `return tx.Commit()`.
The deferred `Rollback` after a successful `Commit` returns `sql.ErrTxDone`
and does nothing.

### Isolation levels

| Level | What Postgres does | What can still go wrong |
|---|---|---|
| `READ COMMITTED` (the default) | Each statement sees what was committed before it started | Read-modify-write code loses updates unless it locks or writes conditionally |
| `REPEATABLE READ` | One snapshot for the whole transaction; updating a row someone changed since fails with `40001` | Write skew: two transactions read overlapping data and write different rows |
| `SERIALIZABLE` | Snapshot isolation plus SSI, which tracks read/write dependencies and aborts with `40001` when no serial order could explain the result | Nothing anomalous, but aborts are part of normal operation and you must retry |

`READ UNCOMMITTED` behaves like `READ COMMITTED` in Postgres: there are no
dirty reads at any level. In pgx you ask for a level with
`pgx.TxOptions{IsoLevel: pgx.Serializable}`. The closest C++ picture of
`SERIALIZABLE` is a compare-and-swap loop around a whole transaction: run
optimistically, validate at the end, start over on conflict.

### Row locks: SELECT ... FOR UPDATE

`FOR UPDATE` locks the rows a `SELECT` returns until the transaction ends.
Another `FOR UPDATE`, `UPDATE` or `DELETE` of those rows waits; a plain
`SELECT` doesn't, because readers read an MVCC snapshot. The variants:
`FOR NO KEY UPDATE` (doesn't block foreign-key checks), `FOR SHARE`,
`NOWAIT` (fail instead of waiting) and `SKIP LOCKED` (Day 12's outbox).

An entry touches several accounts, so it takes several locks, and the order
matters:

=== "C++"

    ```cpp
    void transfer(Account& from, Account& to, std::int64_t minor) {
        std::scoped_lock lk(from.mu, to.mu);  // std::lock's try-and-back-off: any order is safe
        from.balance -= minor;
        to.balance += minor;
    }
    ```

=== "Go"

    ```go
    rows, _ := tx.Query(ctx, `
        SELECT id, type, currency, balance FROM accounts
        WHERE id = ANY($1) ORDER BY id FOR UPDATE`, ids) // locked in id order, whatever the posting order
    locked, err := pgx.CollectRows(rows, scanLocked)
    ```

Postgres has no `std::lock`. A transaction waits for each row lock in turn,
and if two transactions wait for each other, the deadlock detector notices
after `deadlock_timeout` (1s by default) and aborts one with `40P01`. The
fix is the other classic one: a global lock order. `ORDER BY id` sorts
before the locking step, so every `Post` locks its accounts in the same
order and no cycle can form.

### Optimistic or pessimistic

A payment's state changes around a bank call that can take seconds.
Holding a row lock (and a pooled connection) across it would be wasteful,
so payments use a version column instead: read without locking, write only
if nobody else has.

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

### Composite indexes

```sql
CREATE INDEX postings_account_seq ON postings (account_id, seq DESC);
```

A B-tree on `(account_id, seq DESC)` is ordered by account, then by `seq`
descending within each account. `History` asks
`WHERE account_id = $1 ORDER BY seq DESC LIMIT $2`, which is one range in
that order: seek to the account, read `limit` entries, stop. No sort, and no
rows from other accounts. Equality columns go first, the ordering or range
column last. `(seq, account_id)` is ordered by `seq` across all accounts, so
one account's postings are scattered through it. In C++ terms, it's
`std::map<std::pair<AccountID, Seq>, Posting>` with `lower_bound`, against a
map keyed by `std::pair<Seq, AccountID>`.

Postgres indexes primary keys and unique constraints automatically, but not
foreign keys, so `0001_ledger.sql` adds `postings_entry` itself. `EXPLAIN`
shows the plan the planner picked, and `EXPLAIN ANALYZE` runs the query and
adds actual row counts and times; S5 has you read both.

### Migrations embedded in the binary

```go
//go:embed *.sql
var files embed.FS
```

The schema ships inside the binary, so there's nothing to copy at deploy
time. Patterns are relative to the package directory and can't reach outside
it (no `..`), and the variable must be package-level. The runner lists
`*.sql` in name order, skips versions recorded in `schema_migrations`, and
applies the rest. `Apply` takes an `fs.FS`, so tests hand it a
`fstest.MapFS` with a broken migration.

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

## S2 · Internals and gotchas {#s2-internals-and-gotchas}

20 minutes.

### The lost update

<div class="illo" data-illo="lost-update"></div>

Two transactions that read, check and then write an absolute value can both
pass the check: one update is lost. Lock the row before reading, or write
conditionally.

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
    committed? Under `READ COMMITTED`, when `UPDATE`, `DELETE` or
    `SELECT ... FOR UPDATE` waits for a row another transaction is changing
    and that transaction commits, Postgres re-evaluates the `WHERE` clause
    against the new row version and carries on with it. Under
    `REPEATABLE READ` and `SERIALIZABLE` the same situation is a `40001`
    instead, because the new version isn't in the transaction's snapshot.

### Lock order, and the collation trap

<div class="illo" data-illo="lock-order"></div>

Transactions that lock the same rows in different orders can deadlock. Lock
in one order every transaction agrees on, here the database's `ORDER BY id`.

??? info "What's happening"
    `OppositeOrderNoDeadlock` runs 16 goroutines posting 10 entries each, half
    listing account `a` first and half `b` first. A store that locks in posting
    order deadlocks there; with `ORDER BY id FOR UPDATE` they queue.

    The rows come back in the database collation's order, which needn't match
    Go's byte order:

    ```go
    ids := []string{"apple", "Banana", "cherry"}
    slices.Sort(ids)
    fmt.Println(ids) // [Banana apple cherry]: 'B' is 0x42, 'a' is 0x61
    ```

    A linguistic collation such as `en_US.UTF-8` sorts the same three as
    `apple, Banana, cherry`. An early draft of `apply` found each locked account
    with a binary search, assuming the rows were in Go's order: a latent bug
    that `payd`'s lowercase IDs would never have shown. It's a linear scan now
    (entries touch two or three accounts). Lock ordering itself only needs one
    order that every transaction agrees on, and the database supplies it; the
    Go-side `slices.Sort` is only there so `slices.Compact` can drop duplicates.
    If you ever need byte order in SQL, say so: `ORDER BY id COLLATE "C"`.

### One error aborts the transaction

In Postgres, any error inside a transaction marks it aborted. Every later
statement fails with `25P02` ("current transaction is aborted, commands
ignored until end of transaction block") until you roll back. So "try the
`INSERT`, catch `unique_violation` (`23505`) and carry on" doesn't work
inside a transaction without a savepoint. `ON CONFLICT DO NOTHING` turns the
conflict into "zero rows" instead: `CreateAccount` checks `RowsAffected`,
and `Post`'s entries insert ends in `RETURNING created_at`, so no row back
means `ErrEntryExists`.

### Unclosed rows leak connections

A `pgx.Rows` holds its connection until it's closed. Miss `Close` on one
path and the pool shrinks by one connection per call until every request
waits for a connection that never comes back. pgxpool has no acquire
timeout: **the context is the acquire timeout**.
`TestPoolExhaustionHonoursContext` holds both connections of a two-connection
pool, then calls `Balance` with a 100ms deadline: it must return
`context.DeadlineExceeded` after about 100ms, and `pool.Stat()` must count an
empty acquire.

The idiom that can't leak is `rows, _ := q.Query(...)` followed by
`pgx.CollectRows`, `CollectOneRow` or `CollectExactlyOneRow`. The pgx docs
explicitly allow ignoring `Query`'s error: the returned `Rows` carries it,
the collector returns it, and the collector always closes the rows.

!!! warning "C++ instinct"
    `pgx.Rows` looks like a RAII handle and isn't one: nothing closes it when
    it goes out of scope. Treat it like a raw `PGresult*` that also holds a
    connection: close it on every path, or let a collector do it.

### Pool sizing and server-side timeouts

Every connection is a separate Postgres backend process with its own
memory, and the server caps them at `max_connections` (100 by default).
Replicas times `MaxConns`, plus migrations, `psql` sessions and monitoring,
must fit under it. `payd` opens 20 per replica, so four replicas leave room
for the rest; beyond that, a pooler such as PgBouncer sits in front.
`pgstore.Open` also sets two runtime parameters on every connection:

- `statement_timeout`: the server cancels any statement that runs longer.
  It's the backstop for a query whose caller forgot a deadline.
- `idle_in_transaction_session_timeout`: the server ends sessions that sit
  in an open transaction, for example a goroutine stuck between `BEGIN` and
  `COMMIT`. Idle transactions hold their locks and block vacuum.

`MaxConnLifetime` recycles connections, so a pool rebalances after a
failover instead of pinning old backends. `application_name=payd` makes the
connections easy to find in `pg_stat_activity`.

!!! tip "Production note"
    Export `pool.Stat()`: `AcquireCount`, `EmptyAcquireCount`,
    `AcquireDuration`, `AcquiredConns` and `MaxConns`. A rising
    `EmptyAcquireCount` with growing acquire time is pool exhaustion: a leak,
    slow queries holding connections, or a pool too small for the traffic.
    And never wrap `pgxpool.ParseConfig`'s error with the URL in it: it can
    contain the password. `Open` returns a fixed message instead.

### Retries under SERIALIZABLE

`40001` (`serialization_failure`) and `40P01` (`deadlock_detected`) mean the
server rolled the transaction back: nothing happened, and running it again
is safe and likely to work. `InTx` wraps `pgx.BeginTxFunc` in a loop of up
to five attempts with full jitter, a random wait of up to 2, 4, 8 and then
16 ms, so colliding transactions spread out instead of colliding again. The
conflict can surface at any statement or at `COMMIT`, and `Retryable` finds
the code through wrapping with `errors.AsType[*pgconn.PgError]` (Day 1).

`InTx` re-runs the whole function from `BEGIN`, so the function must have no
effects outside the transaction: no HTTP calls, no channel sends, no
appending to a caller's slice without resetting it.
`TestSerializationFailureIsRetryable` shows the abort deterministically by
interleaving two transactions by hand, and `TestInTxRetriesFromTheStart`
checks that the second attempt reads the committed value, so the counter
ends at 2 and the function ran twice.

!!! warning "C++ instinct"
    Retry the transaction, not the statement. Everything the transaction
    read before the failure is stale, exactly like a CAS loop that must
    reload the old value before trying again.

### Fewer round trips while holding locks

Row locks last until `COMMIT`, so every round trip inside the transaction
is time other writers to those accounts spend waiting. `Post` makes four:
`BEGIN`, the `FOR UPDATE` query, one `pgx.Batch` of three statements, and
`COMMIT`. The batch queues the entries insert, the postings insert and the
balance update and sends them together; a `QueryRow` callback reads the
entry's `created_at`, and `SendBatch(...).Close()` returns the first error.
Multi-row writes use `unnest` over arrays (pgx encodes `[]string` as
`text[]` and `[]int64` as `bigint[]`), so an entry with any number of
postings is still one statement. `WITH ORDINALITY ... ORDER BY n` keeps the
postings in entry order for their `seq` values. `History` passes a nil
`*int` for "no limit": `LIMIT NULL` means no limit in Postgres.

### Times survive the round trip, almost

`timestamptz` keeps microseconds and Go's `time.Time` keeps nanoseconds, so
a time with nanoseconds comes back truncated. pgx also returns times in the
local zone. The conformance helpers build times with microsecond precision
and compare in UTC, and `payd` only ever stores instants, never wall-clock
strings.

### Migrations that every replica can run

- **One transaction.** Postgres DDL is transactional, so a failing file
  rolls back the whole run, `schema_migrations` included
  (`TestFailedRunRollsBack`). Some databases commit DDL implicitly; don't
  carry this habit there.
- **`pg_advisory_xact_lock`.** Replicas starting together queue on one
  advisory lock (8 concurrent `Up` calls apply each migration once). The
  transaction-scoped variant is released at `COMMIT` or `ROLLBACK`, and when
  the connection dies. A session lock (`pg_advisory_lock`) on a pooled
  connection stays with that connection when it goes back to the pool if any
  path forgets to unlock.
- **Several statements per file.** `Exec` with no arguments uses the simple
  query protocol, which accepts many statements in one string. With
  arguments pgx uses the extended protocol: one statement only.
- **`CREATE INDEX CONCURRENTLY` can't run in a transaction.** It needs a
  separate, non-transactional step, which `payd` doesn't have yet. A plain
  `CREATE INDEX` blocks writes to the table while it builds.
- **Never edit a migration that has shipped.** Add a new file. `Apply`
  rejects names that aren't `NNNN_description.sql` before it touches the
  database.
- **Store names, not `iota`.** `payments.status` holds `Status.String()`
  and reads back with `ParseStatus`, so reordering the Go constants can't
  change what a stored row means. `accounts.type` is the exception: a
  `smallint` with `CHECK (type BETWEEN 1 AND 5)` holding the `AccountType`
  value, which freezes those constants. Append new types; never reorder.
- **`accounts.balance` is derived data**: a running total that `Post`
  maintains under the row lock, so a balance read and an overdraft check are
  one indexed row instead of a scan. The invariant is that it equals the sum
  of the account's postings, and the conformance suite checks exactly that.

!!! info "Internals"
    `CREATE DATABASE ... TEMPLATE` copies the template database's files.
    `testdb` creates and migrates one template per test binary, then clones
    a fresh database for each test (about 10ms) and drops it with
    `DROP DATABASE ... WITH (FORCE)`, which closes any connections a test
    left open. A template can't be copied while anything is connected to
    it, so `setup` closes its pool before the first clone, and `create`
    issues the `CREATE DATABASE` statements one at a time.

### The gap left for Day 12

The ledger post and the payment `Update` are separate writes. Two concurrent
captures of one payment with different idempotency keys both read version 3,
both post a capture entry, and only then does one `Update` fail with
`ErrConflict` (HTTP 409). The payment row is right; the ledger has two
captures. Version columns stop lost updates on one row, not inconsistency
between two writes. Day 12 puts the state change, the postings and an
outbox row in one transaction. Until then, say so when someone asks.

---

## S3–S5 · Build {#s3-s5-build}

About 60 minutes: one session per step below.

### Start

```sh
cd ~/code/payd
"$COURSE/scripts/sync-tests.sh" 10 . internal/storetest internal/testdb deploy cmd/payd api
go get github.com/jackc/pgx/v5@v5.13.0 github.com/testcontainers/testcontainers-go@v0.45.0 \
  github.com/testcontainers/testcontainers-go/modules/postgres@v0.45.0 \
  github.com/testcontainers/testcontainers-go/modules/podman@v0.45.0
go test ./...   # internal/storetest, migrations and internal/pgstore don't build yet
```

The extra paths are provided in full: `internal/storetest` (the conformance
suite, a normal package), `internal/testdb` (throwaway databases),
`deploy/dev-deps.yaml` (the dev pod), `cmd/payd` (reads
`PAYD_DATABASE_URL`, adds `-migrate`) and `api/openapi.yaml`
(`POST /v1/payouts`). `cmd/payd/main.go` is replaced, so commit first if
you changed it. `testdb` and `cmd/payd` import `migrations` and
`internal/pgstore`, which you write today, so they build from S4 and S5.
Run `go mod tidy` once everything builds. If Day 9 isn't finished,
`"$COURSE/scripts/checkpoint.sh" 09 .` replaces your code with the Day 9
solution. Commit first: it overwrites files.

### Get a database

Tests that need Postgres call `testdb.New(t)`, which gets a server from one
of two places. With neither, they skip with
`testdb: set TEST_DATABASE_URL (see make deps-up) or run with -tags=integration`,
so plain `go test ./...` stays fast and needs nothing running. (`make deps-up`
is the course repo's shortcut for option A.) `-short` skips them too.

**Option A: the dev pod.** `deploy/dev-deps.yaml` is a Pod that
`podman kube play` runs: `postgres:18.7-alpine` on `127.0.0.1:55432`, user,
password and database all `payd`. The port binds to loopback only, on a
number that won't clash with a Postgres you already run, and the
credentials are for local development only.

```sh
podman kube play --replace deploy/dev-deps.yaml
until podman exec payd-deps-postgres pg_isready -h 127.0.0.1 -U payd -d payd; do sleep 1; done
export TEST_DATABASE_URL='postgres://payd:payd@127.0.0.1:55432/payd?sslmode=disable'
go test -race ./...
podman kube down deploy/dev-deps.yaml   # when you're done: the data goes with the pod
```

The `-h 127.0.0.1` matters, here and in the YAML's readiness probe. On
first start the image's entrypoint runs a temporary server that listens
only on the Unix socket while it creates the user and database, then
restarts it with TCP. A socket check reports ready during that window. The
first version of this file checked the socket, reported ready too early,
and `payd` failed to connect. `podman kube play` itself returns once the
container has started, so the `until` loop does the waiting.

**Option B: testcontainers on Podman.** Build with `-tags=integration` and
`internal/testdb/container.go` (`//go:build integration`) starts one
`postgres:18.7-alpine` container per test binary. Point testcontainers at
Podman's Docker-compatible socket:

=== "macOS"

    ```sh
    export DOCKER_HOST="unix://$(podman machine inspect --format '{{.ConnectionInfo.PodmanSocket.Path}}')"
    ```

=== "Linux / WSL2"

    ```sh
    systemctl --user start podman.socket
    export DOCKER_HOST=unix://$XDG_RUNTIME_DIR/podman/podman.sock
    ```

```sh
unset TEST_DATABASE_URL   # it takes precedence over the container
TESTCONTAINERS_PROVIDER=podman TESTCONTAINERS_RYUK_DISABLED=true go test -tags=integration -race ./...
```

- The blank import of `testcontainers-go/modules/podman` registers the
  `podman` provider, and `TESTCONTAINERS_PROVIDER=podman` (or
  `provider=podman` in `~/.testcontainers.properties` from
  [Setup](../setup.md#podman)) selects it.
- Ryuk, testcontainers' reaper container, removes containers that a crashed
  test binary leaves behind. On macOS it needs a rootful Podman machine, so
  the command disables it and `testdb.Main` terminates the container itself
  after the tests. A binary killed mid-run can still leave one:
  `podman rm -f $(podman ps -aq --filter label=org.testcontainers=true)`.
- Never point `DOCKER_HOST` at Docker Desktop; the course runs on Podman
  throughout.
- The container runs with `fsync=off` and friends: a test database that
  loses data on a crash is fine.

Either way, every test gets its own database cloned from the migrated
template and dropped afterwards, so tests never see each other's rows.
Packages that use `testdb` call `testdb.Main` from `TestMain`, which drops
the template and stops the container after `m.Run`. `golangci-lint run`
lints `container.go` too, because `.golangci.yml` sets
`build-tags: [integration]`.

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
    // ... the Day 3-9 fields, unchanged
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
  with their sentinel and leave balances and history untouched. `History`
  is newest first, honors the limit, is empty for an idle account and
  fails with `ErrAccountNotFound` for an unknown one.
- **`NoOverdraft`.** A liability wallet at 100 (stored as -100) can spend 60,
  is refused the next 60 with `ErrInsufficientFunds`, and can spend exactly
  what's left. An asset can't go below zero. A deposit into an already
  overdrawn account is allowed.
- **`ConcurrentDebitsNeverOverdraw`.** 50 concurrent debits of 100 against a
  balance of 1000: exactly 10 succeed and 40 fail with
  `ErrInsufficientFunds`, the balance ends at 0, and it equals the sum of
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
- **`httpapi`.** After a ¥10,000 payment (¥9,700 owed after the 3% fee) a
  ¥9,000 payout is 201 with a `po_` ID, ¥701 more is 422
  `insufficient-funds`, a merchant with no balance gets 422 (not 500), the
  balance reads ¥700, and a zero payout is 400. Twenty concurrent ¥1,000
  payouts against ¥9,700: 9 paid, 11 refused.

### S3 · Overdrafts, versions and payouts in memory {#s3-overdrafts-versions-and-payouts-in-memory}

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

Payouts set `NoOverdraft` on the merchant's payable. Refunds don't: by the
time `payd` posts a refund, the money has gone back to the customer, and a
merchant pushed negative is recovered from future captures.

```sh
go test -race ./internal/ledger ./internal/payment ./internal/httpapi
```

The in-memory `ConcurrentDebitsNeverOverdraw` passes as soon as the check
sits inside `Post`'s critical section. Check the balance with `Balance`
first and `Post` afterwards, and the race detector stays quiet while the
counts come out wrong: a check-then-act race with no data race in it.

### S4 · Migrations and the Postgres ledger {#s4-migrations-and-the-postgres-ledger}

Write `migrations/0001_ledger.sql` (accounts, entries, postings, the two
indexes), `0002_payments.sql` and `migrations.go`. Then
`internal/pgstore/pgstore.go` (`Config`, `Open`, `InTx`, `Retryable`) and
`ledger.go`. `pgstore_test.go` also calls `NewPayments`; until S5, stub it
as `func NewPayments(*pgxpool.Pool) payment.Repository { return payment.NewMemRepository() }`.

```sh
go test -race ./migrations
go test -race -run 'TestLedgerConformance|TestPool|TestSerialization|TestInTx' ./internal/pgstore
```

**Break it on purpose.** Delete `FOR UPDATE` from the lock query in
`pgstore/ledger.go` and run the ledger suite again:

```sh
go test -race -count=1 -run TestLedgerConformance ./internal/pgstore
```

The run behind this page printed, among other lines:

```text
storetest.go:208: 50 debits succeeded and 0 were refused; want 10 and 40
storetest.go:210: Balance(wallet) = USD -4.00, <nil>; want 0
storetest.go:211: Balance(wallet) = USD -4.00 but its postings sum to USD 40.00
```

All 50 read a balance that hadn't moved yet, all 50 passed the check, and
the running total lost updates: the postings say the wallet is USD 40.00
overdrawn, the balance column says it still holds USD 4.00.
`OppositeOrderNoDeadlock` drifted the same way. The exact numbers change
from run to run; the failure doesn't. An in-memory fake can't show you
this, which is the case for running the contract against the real database.
Put `FOR UPDATE` back.

**See it by hand.** With the dev pod running, open two terminals, each with
`podman exec -it payd-deps-postgres psql -U payd -d payd`, and set up a
scratch table in one of them:

```sql
CREATE TABLE lab (id text PRIMARY KEY, balance bigint NOT NULL);
INSERT INTO lab VALUES ('wallet', 100);
```

First without a lock. Each side "pays out 60" by reading, checking and
writing the computed result:

| Terminal 1 | Terminal 2 |
|---|---|
| `BEGIN;` | |
| `SELECT balance FROM lab WHERE id = 'wallet';` shows 100 | |
| | `BEGIN;` |
| | `SELECT balance FROM lab WHERE id = 'wallet';` shows 100 |
| `UPDATE lab SET balance = 40 WHERE id = 'wallet';` | |
| | `UPDATE lab SET balance = 40 WHERE id = 'wallet';` waits |
| `COMMIT;` | the `UPDATE` finishes |
| | `COMMIT;` |

The balance is 40 after two payouts of 60. Reset it with
`UPDATE lab SET balance = 100;` and repeat with
`SELECT balance FROM lab WHERE id = 'wallet' FOR UPDATE;` on both sides.
Terminal 2's `SELECT` now waits, and when terminal 1 commits it returns 40:
the committed value, which fails the check, so terminal 2 runs `ROLLBACK;`.
Finally try the conditional form in both, inside `BEGIN`:
`UPDATE lab SET balance = balance - 60 WHERE id = 'wallet' AND balance >= 60;`.
After a reset, terminal 1 gets `UPDATE 1`, terminal 2 waits and then gets
`UPDATE 0`. Clean up with `DROP TABLE lab;`.

### S5 · Payments, retries and wiring payd {#s5-payments-retries-and-wiring-payd}

Replace the stub with `internal/pgstore/payments.go`: `Create` with
`ON CONFLICT DO NOTHING` and `Version` set to 1, `Get` with `merchant_id`
in the `WHERE` clause (the query itself can't return another merchant's
row), `Update` as the version compare-and-swap, and a scan function that
parses the status name back with `ParseStatus`.

```sh
go test -race ./...
go mod tidy
golangci-lint run
```

`cmd/payd` is provided. Read `openDB`: the URL comes from
`PAYD_DATABASE_URL`, not a flag, so the password doesn't show up in `ps`;
the pool gets 20 connections, a 30-minute lifetime, a 5s statement timeout
and a 10s idle-in-transaction timeout; and migrations run at startup unless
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

The bank owes ¥10,000 (an asset, positive); `payd` owes the merchant ¥700,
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
out, often a backward scan of the primary key on `seq` with a `Filter:`
line. On a big table and a quiet account, that reads most of the table to
find 20 rows. `payd`'s writes to `postings` wait until you roll back.

**Stretch.** Write a variant of `Post` that drops `FOR UPDATE` and runs at
`SERIALIZABLE` through `InTx` instead, and run the conformance suite
against it. Before you run it, predict what 50 writers on one row do to a
five-attempt retry budget, then explain what you see. Or replace the lock
for single-account debits with the conditional `UPDATE` from S2. There are
no course tests for either: the conformance suite is the test.

??? example "Today's tests"

    === "storetest.go"

        ```go
        --8<-- "solutions/day10/internal/storetest/storetest.go"
        ```

    === "pgstore_test.go"

        ```go
        --8<-- "solutions/day10/internal/pgstore/pgstore_test.go"
        ```

    === "migrations_test.go"

        ```go
        --8<-- "solutions/day10/migrations/migrations_test.go"
        ```

    === "payout_test.go"

        ```go
        --8<-- "solutions/day10/internal/httpapi/payout_test.go"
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
    Outside the transaction: assign the ID, validate the shape, collect the
    account IDs with `slices.Sort` and `slices.Compact`, and build three
    column slices for the postings. Inside `InTx`: the `FOR UPDATE` query
    with `id = ANY($1)`; `len(locked) != len(ids)` means an unknown account;
    apply the postings to copies of the balances (find accounts with
    `slices.IndexFunc`); check `NoOverdraft` with `Overdraws(before, after)`.
    Then one `pgx.Batch`: the entries insert with
    `ON CONFLICT (id) DO NOTHING RETURNING created_at`, whose `QueryRow`
    callback turns `pgx.ErrNoRows` into `ErrEntryExists`; the postings insert
    from `unnest($2::text[], $3::bigint[], $4::text[]) WITH ORDINALITY`; and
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
        --8<-- "solutions/day10/migrations/migrations.go"
        ```

    === "0001_ledger.sql"

        ```sql
        --8<-- "solutions/day10/migrations/0001_ledger.sql"
        ```

    === "0002_payments.sql"

        ```sql
        --8<-- "solutions/day10/migrations/0002_payments.sql"
        ```

    === "pgstore.go"

        ```go
        --8<-- "solutions/day10/internal/pgstore/pgstore.go"
        ```

    === "pgstore/ledger.go"

        ```go
        --8<-- "solutions/day10/internal/pgstore/ledger.go"
        ```

    === "payments.go"

        ```go
        --8<-- "solutions/day10/internal/pgstore/payments.go"
        ```

    === "ledger/ledger.go"

        ```go
        --8<-- "solutions/day10/internal/ledger/ledger.go"
        ```

    === "memstore.go"

        ```go
        --8<-- "solutions/day10/internal/ledger/memstore.go"
        ```

    === "memrepo.go"

        ```go
        --8<-- "solutions/day10/internal/payment/memrepo.go"
        ```

    === "service.go"

        ```go
        --8<-- "solutions/day10/internal/payment/service.go"
        ```

Commit when it's green:

```sh
git add -A && git commit -m "Day 10: Postgres stores, migrations, conformance suite"
```

---

## S6 · Drill {#s6-drill}

20 minutes. Set the timer, answer out loud as if to an interviewer (aim
for 3–4 minutes), then open the model answer and compare.

> Two payout requests for the same merchant arrive at the same moment. Each
> checks the balance and debits it, and the account ends up overdrawn. Why,
> and how do you make it impossible?

??? note "Model answer"
    **What's being tested.** Whether you can name a check-then-act race in a
    database, know the tools Postgres gives you and their costs, and prove a
    fix with a test rather than asserting it.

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
       separate read; Postgres re-checks the `WHERE` after waiting for a
       concurrent writer. Ideal for a single-account debit; multi-account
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
       overspending; it doesn't stop one debit being applied twice when the
       client retries after a timeout. That's an idempotency key (Day 11).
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

**Interview checklist items covered today:** connection pools and
context-aware queries (`database/sql` pool settings and their pgxpool
equivalents, what exhaustion looks like), plus the isolation levels, row
locking and indexes from the "Databases and caching" pillar. See the
[interview checklist](../interview/index.md).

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
pgx; a hand-rolled connection pool → `pgxpool`; `pqxx::work` →
`pgx.BeginFunc` (commit on `nil`, roll back otherwise); `std::scoped_lock`
over several mutexes → `ORDER BY id FOR UPDATE`; `compare_exchange` on a
version → `UPDATE ... WHERE version = $2`; GoogleTest typed tests → a
conformance function taking a factory; embedding files with a build step →
`//go:embed`.
