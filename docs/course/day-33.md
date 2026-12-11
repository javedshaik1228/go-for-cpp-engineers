# Day 33 · Recovery points

Today a payment survives a crash half-way. Each step records a recovery
point, so a retried request resumes where the first one stopped, instead of
starting over.

| | Session | What you do |
|---|---|---|
| S1 | [Learn](#s1-learn) | Recovery points (Brandur Leach's pattern). Pinning the bank before the RPC leaves. The subtle trap when ErrAcquirerUnavailable returns. Why MemStore and PGStore clear acquirer on PointCreated |
| S2 | [Build](#s2-build) | Recovery points and HTTP replay |
| S3 | [Finish and explain](#s3-finish-and-explain) | Get today's tests green, then answer one question out loud |

**By the end of today** a retried request resumes from its recovery point, and you can say why a crash between steps is safe.

---

## S1 · Learn {#s1-learn}

20 minutes. Read, and run the snippets that look surprising.

### Recovery points (Brandur Leach's pattern)

An idempotency table that only records "started" and "finished" still gets
into trouble when a request fails halfway through. Following Brandur
Leach's Stripe design, each checkpoint persists *how far* the request got:

1. `started`: key claimed, nothing created yet.
2. `created`: `Payment` row persisted in Postgres (`PaymentID` saved).
3. `authorizing`: `Router` is about to call bank `a1` (`Acquirer` saved).
4. `authorized`: bank approved and `Payment` moved to `StatusAuthorized`.
5. `completed`: response serialized and stored. All later retries replay it.

On retry, `Service.Create` loads the saved `PaymentID` instead of calling
`newID("pay_")` again, skips steps whose state is already persisted, and
pins `AuthRequest.Acquirer` to the saved bank.

### Pinning the bank before the RPC leaves

Look at the race between a crash and a bank call. Suppose `payd` recorded
the acquirer only *after* `Authorize` returned `ErrOutcomeUnknown`. Then a
`SIGKILL` or container OOM while waiting for `a1`'s TCP socket would leave
`Acquirer` empty in the idempotency row. A retry after the pod restarts
wouldn't know which bank might have charged the card.

Instead, `acquirer.Router.Authorize` invokes `payment.ReportAcquirer(ctx, req.PaymentID, b.Name)`
*right before* calling `b.Client.Authorize`. That checkpoints
`PointAuthorizing` with `a1` before the RPC leaves `payd`.

### The subtle trap when ErrAcquirerUnavailable returns

If `a1` returns `ErrAcquirerUnavailable` (nothing happened at `a1`) and
`Router` fails over to `a2`, `ReportAcquirer` updates the checkpoint to
`a2`. If `a2` *also* returns `ErrAcquirerUnavailable`, no bank charged.

`Service.Create` resets the checkpoint back to `created` (clearing
`acquirer`) **only when `req.Acquirer == ""` and `errors.Is(err,
ErrAcquirerUnavailable)`**. Look closely at why that `req.Acquirer == ""`
guard matters. Say an earlier attempt already timed out on `a1`, so
`req.Acquirer == "a1"` is pinned. If `a1`'s circuit breaker happens to be
open on the retry, `Router` returns `ErrAcquirerUnavailable` from
`b1.Breaker.Allow()`. Clearing `req.Acquirer` there would let the *next*
retry wander over to `a2` and double-charge.

### Why MemStore and PGStore clear acquirer on PointCreated

Both stores preserve prior non-empty `PaymentID` and `Acquirer` values across
`Checkpoint` calls so a late step can't erase an earlier ID. The single
explicit exception is `point == PointCreated`, which clears `Acquirer` when
all unpinned banks returned `ErrAcquirerUnavailable`.

---

## S2 · Build {#s2-build}

20 minutes.

You synced the tests for this stretch on [Day 32](day-32.md#s2-build). If Day 32 isn't green yet, finish it first.

### Recovery points and HTTP replay {#s4-recovery-points-and-http-replay}

Update `internal/payment/service.go` (`PaymentID`, `Acquirer`,
`WithRecovery`, `WithPayoutID`, `ReportAcquirer`, resume paths in `Create`
and `Payout`), `internal/acquirer/router.go` (`ReportAcquirer` before
`b.Client.Authorize`), and `internal/httpapi/api.go` and `problem.go`
(`idempotent` wrapper, `409`/`422` mappings).

```sh
go test -race ./internal/payment ./internal/acquirer ./internal/httpapi
```

---

## S3 · Finish and explain {#s3-finish-and-explain}

20 minutes.

Finish today's build step until its tests pass. Then answer the question out loud, as you would to a colleague or an interviewer. Take three or four minutes, then open the model answer to compare.

> Your service crashes after the bank authorised a charge but before the response was stored. What happens on the retry?

??? note "Model answer"
    1. **Record progress as you go:** each step saves a recovery point in the same transaction as its effects.
    2. **On retry,** the handler reads the last recovery point and resumes: it doesn't call the bank again, it reads the stored authorisation.
    3. **Pin the bank before the call leaves,** so a retry asks the same acquirer, with the same bank-side key, and can't authorise twice.
    4. **Some states are uncertain** (a timeout from the bank): resolve them by asking the bank, never by guessing.

## Wrap-up

Next: [Day 34 · Redis cache-aside](day-34.md), which carries on from here.
