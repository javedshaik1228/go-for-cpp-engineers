# Day 63 · Debugging and the five-minute `payd` walkthrough

The last day. Some loops include a debugging round: here's a program and
a bug report, find out what's wrong while thinking aloud. And nearly every
loop asks you to walk through something you've built. You've built
`payd`, across 57 days. Today you tell its story in five minutes.

| | Session | What you do |
|---|---|---|
| S1 | [Learn](#s1-learn) | A method for debugging out loud. The tools, by symptom |
| S2 | [Build](#s2-build) | Three bug reports, three fixes |
| S3 | [Finish and explain](#s3-finish-and-explain) | The five-minute `payd` walkthrough, recorded |

**By the end of today** you can debug a hang, a leak and a wrong result
methodically, out loud. And you can present `payd`, replicas and all, in
five minutes, with a story ready for each follow-up question.

| C++ tool you know | Go tool for the same job |
|---|---|
| `gdb`, `thread apply all bt` | A goroutine dump: `SIGQUIT`, or `/debug/pprof/goroutine?debug=2`. `dlv` for stepping |
| ThreadSanitizer | `go test -race` |
| Valgrind massif, heaptrack | `go tool pprof` heap profiles, `inuse_space` vs `alloc_space` |
| `perf` | CPU profiles, and the execution tracer for latency |

---

## S1 · Learn {#s1-learn}

20 minutes. Read, and run the snippets that look surprising.

### A method for debugging out loud

What the interviewer grades is the method, said aloud:

1. **Reproduce** and state the symptom precisely: hangs, grows, wrong
   output, crashes. Always, or under load?
2. **Gather evidence before theorising:** the error, the stack or
   goroutine dump, a profile, the logs around it.
3. **Form one hypothesis** that explains all the evidence, and say how
   you'll test it.
4. **Test it cheaply:** a print, a smaller input, `-race`, a breakpoint.
5. **Fix the cause, not the symptom,** and add a test that fails without
   the fix.
6. **Ask where else** the same mistake might live.

Resist the urge to edit code at step 1. "Let me read the dump first"
scores better than five quick guesses.

### The tools, by symptom

| Symptom | First tool | What you're looking for |
|---|---|---|
| Hangs, or "all goroutines are asleep" | The goroutine dump | Goroutines blocked on the same channel or lock, and who should have unblocked them |
| Memory or goroutine count grows | `pprof` goroutine and heap profiles, compared over time | A stack that appears more and more times |
| Wrong result, sometimes | `go test -race`, run with `-count=100` | Two goroutines touching one variable |
| Wrong result, always | A failing test with the smallest input | Where the value first goes wrong |
| Slow, or slow sometimes | CPU profile. For tail latency, the execution trace or flight recorder (Day 42) | Time on CPU, or time waiting |

---

## S2 · Build {#s2-build}

20 minutes.

### Three bug reports {#s2-three-bugs}

Each program below reproduces a real bug report. For each: press
**Run**, read the output as evidence, say your hypothesis out loud, then
**Edit** and fix it. About six minutes each. Then open the explanation.

!!! example "Bug 1: the batch job hangs"
    ```go title="examples/tryit/day63-deadlock/main.go"
    --8<-- "examples/tryit/day63-deadlock/main.go"
    ```

??? success "What's wrong"
    The dump shows `main` blocked in `wg.Wait` and five goroutines blocked
    sending on `results`. Each sender waits for a receiver. The only
    receiver is the `range` loop, which can't start until `Wait` returns.
    `Wait` returns only when the senders finish. A cycle.

    Fix: wait and close in a separate goroutine, and range in `main`:

    ```go
    go func() { wg.Wait(); close(results) }()
    for r := range results { sum += r }
    ```

    Or give `results` a buffer of `len(nums)`, which works only because the
    input is small and known. Say which you'd ship and why.

!!! example "Bug 2: goroutines climb until the pod is killed"
    ```go title="examples/tryit/day63-leak/main.go"
    --8<-- "examples/tryit/day63-leak/main.go"
    ```

??? success "What's wrong"
    The count grows by 100 a round: one per timed-out lookup. When the
    context wins the `select`, nobody ever receives from `ch`, so the
    goroutine running `slowLookup` blocks forever on its send, holding
    whatever it references. In production, a heap profile shows the
    memory and a goroutine profile shows the same stack thousands of
    times.

    Fix: `ch := make(chan string, 1)`. The send always completes and the
    goroutine exits even when no one is listening. (Better still, pass the
    context into the slow call so it stops working too.)

!!! example "Bug 3: valid requests fail with a `<nil>` error"
    ```go title="examples/tryit/day63-nilerr/main.go"
    --8<-- "examples/tryit/day63-nilerr/main.go"
    ```

??? success "What's wrong"
    `validate` returns a typed `*ValidationError`. When it's nil, `check`
    converts it to the `error` interface, giving an interface value whose
    type is `*ValidationError` and whose pointer is nil. An interface is
    nil only when both are nil (Day 8), so `err != nil` is true and `%v`
    prints `<nil>`.

    Fix: have `validate` return `error`, or in `check`, `if v :=
    validate(amount). V != nil { return v }. Return nil`. Then search for
    other functions that return concrete error pointers. Linters such as
    `nilnil` and `staticcheck` catch some cases.

---

## S3 · Finish and explain {#s3-finish-and-explain}

20 minutes.

Read [the five-minute walkthrough](../interview/walkthrough.md) once (it
covers Parts 1 to 5). Then add one minute on Part 6, and record yourself
presenting the whole thing out loud: five minutes, no notes beyond the
whiteboard sketch. Play it back, then compare with the model answer.

> Tell me about something you built. Five minutes, then I'll ask
> questions.

??? note "Model answer"
    **What's being tested.** Whether you can tell a system's story at the
    right altitude, choose what matters, and invite the deep dives you're
    strongest in.

    **Six minutes in the shape of the walkthrough page, with Part 6
    folded in:**

    1. **0:00 The problem.** A payments service: authorize, capture,
       refund, with a double-entry ledger in integer minor units, webhooks
       to merchants, and a bank behind gRPC. Correctness first: money is
       never created or lost, and every write is idempotent.
    2. **0:30 Request path.** Middleware for request IDs, metrics, panic
       recovery, load shedding before authentication, hashed API keys
       cached with `singleflight`, a per-merchant rate limit shared in Redis
       with a local fallback.
    3. **1:15 Risk and the bank.** Risk checks fanned out in parallel under
       one deadline. Bank calls with an error taxonomy that decides retry,
       failover or stop, circuit breakers, and idempotency keys on every
       call.
    4. **2:00 Data.** Payments, ledger and outbox in one Postgres
       transaction, accounts locked in a fixed order. Idempotency keys with
       recovery points. The outbox relay running on one replica at a time
       under a lease with fencing tokens.
    5. **3:00 Many replicas.** Read-your-writes from replicas by LSN token.
       Merchants spread on a consistent-hash ring. Refunds as a saga with
       compensations. Membership by gossip. And a small Raft I tested with
       thousands of random faults under `synctest`.
    6. **4:00 Operations.** Ordered graceful shutdown, container-aware
       memory limits, pprof and the flight recorder, and an availability SLO
       with burn-rate alerts that page only when the month's budget is at
       risk.
    7. **4:45 Close with an invitation:** "The parts I'd most like to go
       deeper on are the ledger's locking and the Raft testing." Then stop.

    **Follow-ups to prepare.** One story with numbers (a profile that cut
    allocations, a test that found a bug you'd have shipped). One thing
    you'd do differently. How it would change at ten times the traffic
    (Day 58).

## Wrap-up

**The course is complete.** You've written Go from its syntax to its
runtime. You've built a payments service from money types to a replicated,
observable system. And you've practised every round a Go backend loop
contains.

Keep it sharp:

- Re-run a system design day (58 to 60) a week before each interview,
  against the clock.
- Do one live-coding problem from Day 61 cold each week.
- Use the [rapid-fire drills](../interview/rapid-fire.md) and the
  [target companies](../interview/companies.md) notes before each loop.
- Keep `payd` running and improve one thing a week. It's your portfolio.
