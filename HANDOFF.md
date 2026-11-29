# Handoff: Go for C++ Engineers

State as of 2026-11-29. Read this first when resuming.

## What this repo is

A 14-day course site (Zensical, W3Schools-style theme, built-in 20-minute
Pomodoro timer) teaching Go 1.26 to a senior C++ engineer. Learners build the
capstone `payd` (payments + double-entry ledger) one day at a time.
`solutions/dayNN` is the full `payd` at the END of day NN (module
`example.com/payd`); each day page syncs that day's tests into the learner's
repo with `scripts/sync-tests.sh`.

Hard rules from the user:

- Go 1.26.11 only (`go 1.26.0` + `toolchain go1.26.11` in every go.mod). No Go 1.27 features.
- Six 20-minute sessions per day: S1 Concepts, S2 Internals and gotchas, S3–S5 Build, S6 Drill, then Wrap-up.
- Every Go concept mapped to its C++ equivalent.
- Drills are explain-and-design only; reading lists are free and official only.
- Podman, never Docker Desktop.
- Theme is accepted as is (W3Schools style). Don't redesign it.
- Writing style: plain and direct, no em dashes, no exclamation marks, no hype.

## Status

| Part | Code (`solutions/dayNN`) | Page (`docs/course/day-NN.md`) |
|---|---|---|
| Days 1–7 | Done, committed | Done |
| Day 8 | Done | Draft written by an interrupted agent: complete structure, strict build passes, **not reviewed** |
| Day 9 | Done | **Placeholder**: needs writing |
| Day 10 | Done (unit + integration tests green on Podman) | Draft written by an interrupted agent: complete structure, strict build passes, **not reviewed** |
| Days 11–14 | **Not started** | **Placeholders** |

Also done: home, setup, conventions, course overview, capstone (index, api,
security), interview section (index, companies, take-home, rapid-fire,
extra-drills, walkthrough), reference (Rosetta index, gotchas, reading),
Pomodoro timer (19 node tests), Makefile, lint config, sync/checkpoint scripts.

## What's left, in order

1. **Review the Day 8 and Day 10 drafts** against the code: API blocks match
   the real signatures, "Rules the tests check" match the tests, snippet
   paths, no claims that weren't verified.
2. **Write the Day 9 page** (gRPC, retries, circuit breakers). Facts to use
   are in "Day 9" under API decisions below. Sync command:
   `sync-tests.sh 09 . proto buf.gen.yaml internal/sim cmd/sim cmd/payd`.
3. **Day 11 code**, then page: idempotency and Redis.
   - `internal/idempotency`: keys table (migration 0003), request fingerprint
     (hash of method, path, body), recovery points, 409 for a key still in
     flight, 422 for the same key with a different body, replay of the stored
     response. The bank is pinned on retry via `AuthRequest.Acquirer`.
   - go-redis v9.24.1 cache-aside for merchant lookups with TTL jitter;
     `internal/testredis` (TEST_REDIS_URL or testcontainers `redis:8.12.0-alpine`).
   - Add Redis to `deploy/dev-deps.yaml`. Stretch: GCRA rate limiting in Redis.
   - Drill: idempotency end to end, crash included.
4. **Day 12 code**, then page: dual writes and the outbox.
   - Outbox row written in the same transaction as the state change.
   - Relay with `FOR UPDATE SKIP LOCKED`.
   - `internal/broker`: partitioned in-memory broker with consumer groups,
     acks, redelivery, and a bound.
   - Idempotent consumer, and a webhook enqueuer that dedups by `event_id`.
   - Close the Day 10 gap: the ledger post and the payment update are
     separate writes.
   - Drill: why not publish right after commit.
5. **Day 13 code**, then page: webhooks and shutdown.
   - Dispatcher: leases, workpool, per-merchant bulkhead.
   - HMAC signature header `t=...,v1=...`; retries with backoff, then a DLQ.
   - `sim webhook-sink`.
   - `internal/app`: ordered graceful shutdown (readiness flip, http
     Shutdown, gRPC GracefulStop, drain workers).
   - Drill: SIGTERM in the middle of a delivery.
6. **Day 14 code**, then page: production and war stories.
   - `cmd/load`; `internal/chaos` behind build tag `chaos`.
   - `internal/memlimit`: read cgroup v2 `memory.max`, set 90% with `debug.SetMemoryLimit`.
   - Multi-stage Containerfile on `gcr.io/distroless/static-debian12:nonroot`
     (verify the tag); `deploy/payd-pod.yaml` and `deploy/k8s/`.
   - Three incident labs (pprof, flight recorder).
   - Drill: the 5-minute `payd` walkthrough.
7. **Final pass**
   - Link every day in the Day column of `docs/course/index.md` (only Day 1 is linked now).
   - Mark every home day-map card `is-ready` with a link in `docs/index.md` (only D01 now).
   - The Day 3 page must tell learners to `git rm internal/ledger/ledger_test.go` before syncing (old Day 2 test).
   - Run `make check` and `make test-integration DAY=NN` for days 10–14, then commit.

Write each page after its code, using `docs/course/day-07.md` as the
template. Pages 2–7 and the 8/10 drafts were written by sub-agents given a
detailed outline: the code to read, the stories that happened, the
sync-tests command with its provided paths, the drill, and the style rules.

## Hosting (decide in the next session)

The site is currently configured for **local hosting only**:
`site_url: http://localhost:8000/`, GitHub URLs removed, "CI" wording
replaced by `make check`.

`.github/workflows/site.yml` exists. On a push to `main` it runs the timer
tests and the strict build, then deploys to GitHub Pages. The deploy step
fails until Pages is enabled with the source set to "GitHub Actions". To host
on Pages:

- set `site_url` to `https://javedshaik1228.github.io/go-for-cpp-engineers/`;
- optionally restore `repo_url`/edit links in `mkdocs.yml`;
- re-check pages that say "local only".

## Pushing

`origin` is `https://github.com/javedshaik1228/go-for-cpp-engineers.git`.
On this laptop, HTTPS pushes fail with a 403: the cached HTTPS credential is
the work account `pjshaik1_amadeus`. Push over SSH with the personal key
instead:

```sh
GIT_SSH_COMMAND='ssh -i ~/.ssh/id_ed25519_javedshaik1228 -o IdentitiesOnly=yes' \
  git push git@github.com:javedshaik1228/go-for-cpp-engineers.git main
```

## Environment

- Go: `export PATH=$HOME/sdk/go1.26.11/bin:$HOME/sdk/bin:/opt/homebrew/bin:/usr/bin:/bin:/usr/sbin:/sbin GOTOOLCHAIN=go1.26.11 GOFLAGS=`
  (set PATH explicitly in every shell).
- golangci-lint v2.15.0 in `~/sdk/bin`.
- Site: `make site-serve` (http://localhost:8000/). Strict build:
  `.venv/bin/zensical build --clean --strict`; retry if it says the cache
  directory couldn't be removed (the live server rebuilds at the same time).
- Podman 6.1 machine `podman-machine-default`, rootless (it was left running).
  - Integration tests: `make test-integration DAY=10`, which sets `DOCKER_HOST`
    from `podman machine inspect`, `TESTCONTAINERS_PROVIDER=podman` and
    `TESTCONTAINERS_RYUK_DISABLED=true`.
  - Dev pod: `make deps-up DAY=10` / `make deps-down DAY=10`, which runs
    Postgres on 127.0.0.1:55432 as payd/payd/payd.
- Pinned images:
  - `postgres:18.7-alpine` and `redis:8.12.0-alpine` (both pulled);
  - `golang:1.26.11`, `valkey/valkey:9.2.1-alpine`;
  - `gcr.io/distroless/static-debian12:nonroot` (tag not verified).
- Pinned modules:
  - x/sync v0.25.0, goleak v1.3.0, prometheus client_golang v1.25.0;
  - grpc v1.85.0, protobuf v1.36.12, otel v1.47.0;
  - protoc-gen-go v1.36.12, protoc-gen-go-grpc v1.6.2 (`tool` directives);
  - buf via `go run github.com/bufbuild/buf/cmd/buf@v1.75.0`;
  - pgx v5.13.0; testcontainers-go and its postgres/podman modules v0.45.0;
  - go-redis v9.24.1 (Day 11);
  - benchstat via `go run golang.org/x/perf/cmd/benchstat@v0.0.0-20261117185222-4febdb082b2c`.

## API decisions (keep later days consistent)

- **ledger.** `AccountID string`; `AccountType` (iota, zero invalid, `Valid`, `DebitNormal`, `Overdraws(before, after)`).
  - `Account{ID, Type, Currency}`; `Posting{EntryID, Account, Amount}` (+ debit, − credit).
  - `Entry{ID, Description, Postings, CreatedAt, NoOverdraft []AccountID}`.
  - `Store`: CreateAccount, Account, Post, Balance, History (newest first; limit ≤ 0 means all).
  - `MemStore` uses an RWMutex. Post makes 3 allocations, pinned by `alloc_test.go`.
- **payment.**
  - `Payment` has embedded `Timestamps`, plus Source, Acquirer, AcquirerRef, RiskScore, FailureReason, and a repo-owned `Version`.
  - Errors: ErrNotFound, ErrAcquirerUnavailable (503), ErrOutcomeUnknown (504), ErrExists, ErrConflict (409), ErrInvalidAmount.
  - `Service{Risk, Acquirer, Ledger, Payments, Now}` with Create/Get/Capture/Void/Refund/Balance/Payout.
  - Account names: `acquirer:A:receivable:CCY`, `merchant:M:payable:CCY`, `revenue:fees:CCY`, `payouts:in-flight:CCY`.
  - Payouts set NoOverdraft on the payable; refunds may go negative.
- **Day 8.**
  - httpapi: `New(Config)`, `Admin(metrics, ready)`.
  - Middleware: RequestID, Observe (the route comes from `mux.Handler(r)`, because `r.Pattern` isn't visible on the outer request), Recover, Authenticate, RateLimit.
  - problem+json errors; strict JSON decoding.
  - ratelimit: GCRA. A float token bucket drifted and allowed 91 of 100: a lesson on the page.
  - Dev key `payd_sk_test_dev_m42`; API on 127.0.0.1:8080, admin on :9090.
- **Day 9.**
  - `breaker.New(threshold, openFor, onChange)`: consecutive failures, atomic CAS, monotonic epoch.
  - `acquirer.Client` classifies errors:
    - Unavailable → ErrAcquirerUnavailable: fail over to the next bank;
    - DeadlineExceeded/Canceled/Unknown/Internal → ErrOutcomeUnknown: retry the same bank with the same key, never fail over;
    - any other error → no retry, and the call counts as a breaker success.
  - `Router{Banks, AttemptTimeout, MaxAttempts, BaseBackoff, MaxBackoff}`: full jitter; Authorize is never hedged.
  - `risk.GRPC`; `obs.SetupTracing`, `ClientInterceptor`, `ServerInterceptor`.
  - `cmd/sim risk|acquirer` with control endpoints `/failure-rate`, `/latency`, `/stats`.
  - payd flags: `-risk-addrs`, `-acquirers`, `-trace`.
  - Smoke test: set a1's failure rate to 1, its breaker opens after 5 failures, and payments go to a2.
- **Day 10.**
  - `migrations` (root package): embedded SQL; `Up`/`Apply` run in one transaction under `pg_advisory_xact_lock`.
  - `pgstore`: `Open(ctx, url, Config)`; `InTx` retries 40001 and 40P01; `Retryable`.
  - `pgstore.Ledger` uses `FOR UPDATE ORDER BY id` and a 3-statement batch; `pgstore.Payments` does CAS on version.
  - Test helpers: `storetest.Ledger`/`Payments`; `testdb.New`/`Empty`/`URL`/`Main` (template database clone).
  - cmd/payd reads the `PAYD_DATABASE_URL` env var and has a `-migrate` flag.
  - Lesson: with FOR UPDATE removed, "50 debits succeeded and 0 refused".
  - Known gap, fixed on Day 12: the ledger post and the payment update are separate writes.
