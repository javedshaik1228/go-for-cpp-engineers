# Day 28 · Postgres in your workspace

Until today `payd` forgets everything when it stops. Today the ledger and
the payments move into Postgres, behind the interfaces they've had since Day
7. A shared conformance suite runs one contract against the in-memory stores
and the Postgres ones. It includes the test a payments ledger lives or dies
by: fifty debits racing for one balance. Along the way you meet pgx and its
pool, isolation levels, row locks and version columns, migrations, composite
indexes and `EXPLAIN`, and throwaway databases on Podman.

| | Session | What you do |
|---|---|---|
| S1 | [Learn](#s1-learn) | pgx, pgxpool and database/sql. Transactions. Pool sizing and server-side timeouts. Unclosed rows leak connections |
| S2 | [Build](#s2-build) | Set up |
| S3 | [Finish and explain](#s3-finish-and-explain) | Get today's tests green, then answer one question out loud |

**By the end of today** Postgres runs in your workspace and the tests can reach it, and you can explain what a connection pool protects.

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

## S1 · Learn {#s1-learn}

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
| Connection cap | `MaxConns`. Default 4 or the CPU count, whichever is larger | `SetMaxOpenConns`. Default unlimited |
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
too. `BeginTxFunc` takes `pgx.TxOptions`. The zero value means the server's
default isolation level. In `database/sql` you write the pattern yourself:
`tx, err := db.BeginTx(ctx, nil)`, `defer tx.Rollback()`, `return tx.Commit()`.
The deferred `Rollback` after a successful `Commit` returns `sql.ErrTxDone`
and does nothing.

### Pool sizing and server-side timeouts

Every connection is a separate Postgres backend process with its own
memory, and the server caps them at `max_connections` (100 by default).
Replicas times `MaxConns`, plus migrations, `psql` sessions and monitoring,
must fit under it. `payd` opens 20 per replica, so four replicas leave room
for the rest. Beyond that, a pooler such as PgBouncer sits in front.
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

---

## S2 · Build {#s2-build}

20 minutes.

### Start

```sh
cd ~/code/payd
course sync 28 . internal/storetest internal/testdb deploy cmd/payd api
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
Run `go mod tidy` once everything builds. If Day 27 isn't finished,
`course checkpoint 27 .` replaces your code with the Day 27
solution. Commit first: it overwrites files.

### Get a database

Tests that need Postgres call `testdb.New(t)`, which gets a server from one
of two places. With neither, they skip with
`testdb: set TEST_DATABASE_URL (see make deps-up) or run with -tags=integration`,
so plain `go test ./...` stays fast and needs nothing running. (`make deps-up`
is the course repo's shortcut for option A.) `-short` skips them too.

**Option A: the dev pod.** `deploy/dev-deps.yaml` is a Pod that `podman kube
play` runs: `postgres:18.7-alpine` on `127.0.0.1:55432`, user, password and
database all `payd`. The port binds to loopback only, on a number that won't
clash with a Postgres you already run. The credentials are for local
development only.

```sh
podman kube play --replace deploy/dev-deps.yaml
until podman exec payd-deps-postgres pg_isready -h 127.0.0.1 -U payd -d payd; do sleep 1; done
export TEST_DATABASE_URL='postgres://payd:payd@127.0.0.1:55432/payd?sslmode=disable'
go test -race ./...
podman kube down deploy/dev-deps.yaml   # when you're done: the data goes with the pod
```

The `-h 127.0.0.1` matters, here and in the YAML's readiness probe. On first
start, the image's entrypoint runs a temporary server that listens only on
the Unix socket while it creates the user and database. Then it restarts the
server with TCP. A socket check reports ready during that window. The first
version of this file checked the socket, reported ready too early, and
`payd` failed to connect. `podman kube play` itself returns once the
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
  the command disables it and `testdb.Main` stops the container itself
  after the tests. A binary killed mid-run can still leave one:
  `podman rm -f $(podman ps -aq --filter label=org.testcontainers=true)`.
- Never point `DOCKER_HOST` at Docker Desktop. The course runs on Podman
  throughout.
- The container runs with `fsync=off` and friends: a test database that
  loses data on a crash is fine.

Either way, every test gets its own database cloned from the migrated
template and dropped afterwards, so tests never see each other's rows.
Packages that use `testdb` call `testdb.Main` from `TestMain`, which drops
the template and stops the container after `m.Run`. `golangci-lint run`
lints `container.go` too, because `.golangci.yml` sets
`build-tags: [integration]`.

---

## S3 · Finish and explain {#s3-finish-and-explain}

20 minutes.

Finish today's build step until its tests pass. Then answer the question out loud, as you would to a colleague or an interviewer. Take three or four minutes, then open the model answer to compare.

> How would you size a database connection pool for a Go service, and what happens when it's too small or too large?

??? note "Model answer"
    1. **Too small:** requests queue for a connection and latency climbs, even though the database is idle.
    2. **Too large:** across many replicas the database runs out of connections or thrashes. Each Postgres connection is a process.
    3. **Size from the database outward:** total connections the database
       can serve, divided by replicas. Then check with pool metrics: acquire
       wait time, idle and in-use counts.
    4. **Always release:** close rows and commit or roll back transactions, or the pool leaks until it's empty.

## Wrap-up

Next: [Day 29 · Isolation and optimistic locking](day-29.md), which carries on from here.
