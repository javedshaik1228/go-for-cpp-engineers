# Day 62 · Take-home: a small service from an empty folder

Many startups replace a live round with a take-home: a small service, two to
four hours. Reviewers judge it on what they see in ten minutes of reading.
Today you do one in three sessions, from `go mod init` to a README, and then
compare it against a reference and a reviewer's checklist.

| | Session | What you do |
|---|---|---|
| S1 | [Plan and skeleton](#s1-plan) | Read the brief, decide, write the README's assumptions, get one test passing |
| S2 | [Build](#s2-build) | The domain logic, correct under concurrency and expiry |
| S3 | [Finish and explain](#s3-finish-and-explain) | HTTP, shutdown, README. Then the reviewer's checklist and the reference |

**By the end of today** you have a small, reviewable Go service that never
oversells under 200 concurrent requests. It has tests, a README that
explains its trade-offs, and graceful shutdown, and you wrote it in about an
hour.

| A take-home reviewer looks for | Where you've done it before |
|---|---|
| Domain logic apart from HTTP | `internal/ledger` vs `internal/httpapi` |
| Errors mapped to statuses in one place | `problem.go` (Day 23) |
| Correctness under concurrency, proven | Every `-race` run since Day 13 |
| Timeouts, limits and shutdown | Days 22 and 40 |

---

## S1 · Plan and skeleton {#s1-plan}

20 minutes.

### The brief {#s1-the-brief}

> **Stock reservations.** Shoppers reserve items while they pay. Build an
> HTTP service that holds stock for a reservation for ten minutes. Then it
> either sells the stock (confirm) or releases it (cancel). When the time
> runs out, it releases the stock on its own. It must never sell more than
> the stock.
>
> - `GET /items/{sku}` returns stock, reserved and available counts.
> - `POST /reservations` with `{"sku": "tee", "quantity": 2}` returns 201
>   and the reservation, 409 if not enough is available, 404 for an
>   unknown SKU, 400 for a bad body. Support an `Idempotency-Key` header.
> - `GET /reservations/{id}`. `POST /reservations/{id}/confirm` (410 if
>   expired). `DELETE /reservations/{id}` (409 if already confirmed).
> - Stock can be seeded in code. No database required. Explain what you'd
>   use in production.

Read the [take-home playbook](../interview/take-home.md) section
"Before you write code" (five minutes). Then:

1. **Write the README's Assumptions section first**, before any code. Say
   what "never oversell" means with expiry, and whether confirming twice is
   an error. Say what an idempotency key covers, and what's out of scope.
   Two minutes of writing here saves the reviewer guessing.
2. **Skeleton:** `go mod init`, a `reserve` package with `New(stock
   map[string]int, ttl time.Duration) *Service` and
   `func (s *Service) Handler() http.Handler`, and `cmd/reserve/main.go`.
3. **First test green:** reserving two of five leaves three available.

The acceptance tests below talk only to `reserve.New(...).Handler()`, so
any design that keeps that constructor passes them. Copy them in once your
skeleton compiles (module path `example.com/examples`, package path
`interview/reserve`, or edit the import).

??? note "Acceptance tests: `reserve_test.go`"
    ```go
    --8<-- "examples/interview/reserve/reserve_test.go"
    ```

---

## S2 · Build {#s2-build}

20 minutes.

### The domain {#s2-the-domain}

The heart of it is one operation: check what's available and hold it,
atomically. Decide how before you type:

- **What's available** is stock minus live holds. "Live" depends on the
  clock, so an expired hold should stop counting the moment it expires,
  without a background job having to run first. Compute it, or mark holds
  expired whenever you look at them.
- **Atomicity:** one mutex around stock and reservations makes
  check-then-hold a single step. Say in the README why that's fine here: all
  in memory, and operations take microseconds. Then say what you'd do with a
  database: `SELECT … FOR UPDATE` on the item row, or a conditional `UPDATE
  items SET reserved = reserved + $n WHERE stock - reserved >= $n`.
- **Confirm** turns a hold into a sale: it leaves stock for good.
  **Cancel** releases it. Expired ones release themselves.
- **Idempotency:** store key → reservation ID. A retry returns the same
  reservation. The same key with a different body is an error.
- **Memory:** finished reservations pile up. A `Sweep` method on a ticker
  forgets old ones.

```sh
go test -race ./...
```

`TestNeverOversellsUnderConcurrency` fires 200 reservations at 50 units
at once and expects exactly 50 to succeed. `TestExpiredReservationsReleaseStock`
runs in a `synctest` bubble: ten minutes pass in microseconds.

---

## S3 · Finish and explain {#s3-finish-and-explain}

20 minutes.

### Finish {#s3-finish}

- **HTTP:** decode strictly (`DisallowUnknownFields`, a body size
  limit), map domain errors to statuses in one function, JSON errors.
- **`cmd/reserve`:** flags with defaults, `slog`, server timeouts, the
  sweeper on a ticker, and graceful shutdown on `SIGTERM`
  (`signal.NotifyContext`, then `Shutdown` with a deadline).
- **README:** how to run and test it, assumptions, design in five lines,
  trade-offs, and "what I'd do next" (persistence, multiple instances,
  metrics).

Then go through the playbook's [pre-submission checklist](../interview/take-home.md#pre-submission-checklist)
item by item, and compare with the reference.

??? success "Reference: the domain (`reserve.go`)"
    ```go
    --8<-- "examples/interview/reserve/reserve.go"
    ```

??? success "Reference: HTTP (`http.go`)"
    ```go
    --8<-- "examples/interview/reserve/http.go"
    ```

??? success "Reference: the binary (`cmd/reserve/main.go`)"
    ```go
    --8<-- "examples/interview/reserve/cmd/reserve/main.go"
    ```

### Explain {#s3-explain}

Answer out loud, as in the follow-up call most take-homes end with:

> Your service runs on one machine with everything in memory. We need
> three instances behind a load balancer. What changes?

??? note "Model answer"
    1. **State moves out of the process:** stock, holds and idempotency
       keys go to Postgres, since the instances must agree on what's
       available.
    2. **Atomic hold in the database:** a conditional update,
       `UPDATE items SET reserved = reserved + $n WHERE sku = $1 AND stock -
       reserved >= $n`, in the same transaction as inserting the
       reservation. Zero rows updated means out of stock. No application
       lock can do this across instances.
    3. **Expiry needs care:** with a `reserved` counter, something must
       subtract expired holds. Use a sweeper with `FOR UPDATE SKIP LOCKED`:
       one instance's work at a time, and any instance can run it. Then
       either treat expired-but-unswept holds as free in the availability
       check, by computing from the reservations table, or accept a sweep
       interval of lag. Say which. Say which.
    4. **Idempotency keys** become a table with a unique constraint,
       written in the same transaction.
    5. **Hot items:** one row per SKU is a contention point on a sale day.
       Split it into several stock buckets if needed (Day 48).
    6. **The rest** is the usual: health checks, metrics, an SLO on
       reservation latency (Day 57).

## Wrap-up

Next: [Day 63 · Debugging and the five-minute walkthrough](day-63.md).
