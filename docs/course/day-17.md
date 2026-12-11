# Day 17 · errgroup and hedging

Today the risk engine bounds how many checks run at once and hedges slow ones by asking a second replica. `errgroup` does the bounding. Hedging is a pattern you'll meet in every interview about tail latency.

| | Session | What you do |
|---|---|---|
| S1 | [Learn](#s1-learn) | errgroup. Three shapes of concurrent work. Why the engine uses errgroup only as a limiter. Hedged requests |
| S2 | [Build](#s2-build) | Bounded concurrency and hedging |
| S3 | [Finish and explain](#s3-finish-and-explain) | Get today's tests green, then answer one question out loud |

**By the end of today** checks run with bounded concurrency and hedging, and you can say when hedging a request is safe.

---

## S1 · Learn {#s1-learn}

20 minutes. Read, and run the snippets that look surprising.

### errgroup

`golang.org/x/sync/errgroup` is a `WaitGroup` plus errors plus, optionally,
cancellation and a concurrency limit:

```go
g, ctx := errgroup.WithContext(ctx) // ctx is cancelled on the first error, or when Wait returns
g.SetLimit(8)                       // at most 8 running; g.Go blocks for a free slot
results := make([]Result, len(jobs))
for i, j := range jobs {
    if ctx.Err() != nil {
        break // something failed: stop launching
    }
    g.Go(func() error {
        r, err := process(ctx, j)
        if err != nil {
            return fmt.Errorf("job %d: %w", i, err)
        }
        results[i] = r // indexed writes: no channel, no lock
        return nil
    })
}
if err := g.Wait(); err != nil { // waits for every task, returns the first error
    return nil, err
}
```

- The zero `errgroup.Group` works: no limit, no cancellation.
- `Go` blocks while the limit is reached. `TryGo` returns `false` instead.
- `Wait` returns only the first error. To report all of them, record them
  yourself and `errors.Join` them.
- A panic in a task isn't recovered. It crashes the process like a panic in
  any goroutine. v0.25.0 deliberately doesn't carry panics over to `Wait`.

| | `sync.WaitGroup` | `errgroup.Group` |
|---|---|---|
| Errors | Yours to collect | `Wait` returns the first one |
| Cancellation | Yours to wire up | `WithContext` cancels on the first error |
| Concurrency limit | None | `SetLimit`, `TryGo` |
| Lives in | The standard library | `golang.org/x/sync` |

### Three shapes of concurrent work

- **Fan-out, fan-in.** Start N, gather N. Day 13's `Evaluate`. Results go
  into a slice by index, or onto a channel tagged with their index.
- **Bounded parallelism.** The same, at most K at a time: `SetLimit`, or a
  fixed set of K workers reading jobs from a channel, as in today's pool.
- **Pipelines.** Stages joined by channels. Each stage closes its output
  when its input is drained, and every stage selects on `ctx.Done()` so the
  whole pipeline unwinds when the consumer stops reading.

### Why the engine uses errgroup only as a limiter

In `Evaluate`, a checker that fails doesn't fail the evaluation. It's a
missing signal: data for the policy. So every task returns `nil`. The engine
doesn't use `WithContext`, because its own timeout context does the
cancelling. It doesn't call `Wait` either: the collector stops at the
deadline. The stragglers, and the launcher (Hint 2), exit by themselves.
Their context is cancelled, and the results channel has room for them.
What's left of errgroup is `SetLimit`'s semaphore, and using only that part
is fine. A buffered channel of tokens would do the same job.

---

### Hedged requests

A hedge attacks tail latency. Send the request. If no answer has arrived
after a delay, send a second copy to another replica, take whichever answers
first, and cancel the other.

- **Only for idempotent calls**: a risk check, a read. Never a charge or
  anything else that moves money: two winners mean two charges.
- **It costs load.** Budget it. Hedging only after about the p95 latency
  means roughly 5% of requests send a second copy. A fixed `after` is the
  simple version. Production systems often track the percentile.
- **Cancel the losers and let them exit**: a derived context with
  `defer cancel()`, and an answers channel buffered to the number of
  replicas.
- A replica that **fails fast** should start the next one at once, not wait
  out the delay.

---

## S2 · Build {#s2-build}

20 minutes.

You synced the tests for this stretch on [Day 16](day-16.md#s2-build). If Day 16 isn't green yet, finish it first.

### Bounded concurrency and hedging {#s4-bounded-concurrency-and-hedging}

Add `MaxInFlight` with an `errgroup.Group` and `SetLimit`. Start from a
separate goroutine that stops once `ctx` is done (Hint 2 says why). Then write `Hedged`:

1. Start `replicas[0]`.
2. Start the next replica when a timer fires or the current one fails.
3. Return the first success under the hedge's name, and cancel the rest on the way out.

Put the comment about idempotency on it.

```sh
go test -race -run 'Bounds|Hedged' ./internal/risk
```

---

## S3 · Finish and explain {#s3-finish-and-explain}

20 minutes.

Finish today's build step until its tests pass. Then answer the question out loud, as you would to a colleague or an interviewer. Take three or four minutes, then open the model answer to compare.

> What is a hedged request, and when is it safe to hedge?

??? note "Model answer"
    1. **Hedging** sends a second copy of a slow request to another replica
       after a delay, often the p95 latency. It takes whichever answers
       first, which cuts tail latency.
    2. **It's safe only for idempotent or read-only work**, such as risk checks, which only read. Never hedge a charge: two authorisations can move money twice.
    3. **Cost:** extra load, bounded by hedging only the slow tail and cancelling the loser through its context.
    4. **In Go**, a `select` over two results plus a timer, with the shared context cancelled when the first one returns.

## Wrap-up

Next: [Day 18 · Leaks and worker pools](day-18.md), which carries on from here.
