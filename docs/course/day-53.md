# Day 53 · Two-phase commit and sagas

A refund touches three systems: `payd`'s ledger, the bank, and the
merchant's webhook. None of them can share a transaction with the others.
Today is about the two ways to make a multi-service operation hang together,
and why payment systems almost always choose the second. Then you build a
saga runner for `payd`'s refunds that survives crashes.

| | Session | What you do |
|---|---|---|
| S1 | [Learn](#s1-learn) | Two-phase commit and why it blocks. Sagas and compensations. Crashes, retries and keys |
| S2 | [Build](#s2-build) | A refund saga with compensations |
| S3 | [Finish and explain](#s3-finish-and-explain) | Get today's tests green, then answer one question out loud |

**By the end of today** `internal/saga` runs a refund's steps in order, and
undoes the completed ones in reverse when a step fails. It resumes from its
log after a crash, without refunding twice.

| C++ you know | Go you'll use today |
|---|---|
| RAII rollback: destructors undo on the way out | Compensating steps run in reverse, but each is a new, committed action |
| A transaction log replayed after a crash | `saga.Log`: progress saved after every step |
| Exponential backoff in a retry loop | `time.NewTimer` in a `select` with `ctx.Done()`, doubling up to a cap |

---

## S1 · Learn {#s1-learn}

20 minutes. Read, and run the snippets that look surprising.

### Two-phase commit and why it blocks

**Two-phase commit** (2PC) makes several databases commit together. A
coordinator asks every participant to **prepare**: do the work, lock
what it touched, write it durably, and promise to commit if asked. If
all say yes, the coordinator writes its decision and tells everyone to
**commit**. If any says no, everyone aborts.

It's atomic, and it has two costs that rule it out between services:

- **Locks are held across the network round trips**, so throughput drops
  and a slow participant slows everyone.
- **It blocks if the coordinator dies** after the participants prepared.
  They've promised to obey and can't decide alone, so their locks stay held
  until the coordinator returns.

And the bank's API doesn't speak XA anyway. 2PC lives on **inside** one
system. Databases use it between their own shards: Spanner pairs it with
Paxos, so the coordinator can't simply vanish. Kafka transactions use a
variant.

### Sagas and compensations

<div class="illo" data-illo="saga"></div>

A **saga** (Garcia-Molina and Salem, 1987) gives up atomic isolation.
Each step commits locally, right away. Each step also has a
**compensating action** that semantically undoes it. If a step fails, the
saga runs the compensations of the completed steps in reverse order.

A `payd` refund:

| Step | Does | Compensation |
|---|---|---|
| hold | Moves the refund amount into a "refund pending" ledger account | Releases the hold |
| bank | Asks the bank to refund the card | Can't un-refund a card: flag for manual review, or charge again with consent |
| settle | Posts the final ledger entries | Posts reversing entries |
| notify | Sends `refund.succeeded` to the merchant | Sends `refund.failed` |

Things to say about it in an interview:

- **Compensation isn't rollback.** The hold was visible to anyone reading
  the balance while it existed. Sagas give you **eventual** atomicity
  and no isolation: design each intermediate state to be safe to
  observe. A "refund pending" status is a **semantic lock**: other
  operations see it and wait or refuse.
- **Order the steps by how hard they are to undo.** Put the steps that
  can't be compensated (the bank) as late as possible, after everything
  that's likely to fail.
- **Orchestration or choreography.** An orchestrator (today's runner, or
  Temporal, or AWS Step Functions) drives the steps and holds the state.
  Choreography has each service react to the previous one's events: no
  central brain, but the flow is hard to see and change.

### Crashes, retries and keys

The orchestrator itself can die. So it records progress in a **saga log**,
ideally in the same database transaction as its own first step. A restarted
process resumes each unfinished saga from its log.

That has a consequence: a step can run **twice**. It finished, then the
process died before recording it. So every step gets an **idempotency key**
derived from the saga and step (`rf_1/bank`), the same on every run. It
passes the key to the downstream call: Day 32's idempotency keys, now on the
calling side. The bank refunds once per key.

Two more rules:

- **A failed step gets compensated too.** "The bank timed out" doesn't
  mean the bank didn't refund. Its compensation must be safe whether or
  not the step happened.
- **Compensations must eventually succeed.** They're retried with backoff,
  indefinitely, and alert when they've been stuck too long. A saga half
  compensated is the worst state to leave money in.

---

## S2 · Build {#s2-build}

20 minutes.

### Start

```sh
cd ~/code/payd
course sync 53 .
go test ./internal/saga
```

This syncs the tests for Days 53 to 55: `internal/saga` (today),
`internal/ratelimit` (Day 54), and `internal/shed` and
`internal/httpapi` (Day 55). Only `saga` builds today. The
`ratelimit` and `httpapi` tests reference types you add on Days 54 and
55. If Day 52 isn't finished, `course checkpoint 52 .` restores it.

### The API to implement

```go
// internal/saga
type Step struct {
    Name string
    Do   func(ctx context.Context, key string) error
    Undo func(ctx context.Context, key string) error // nil: nothing to undo
}
type Status int // Running, Compensating, Done, Compensated
type State struct {
    Status Status
    Next   int    // running: steps done; compensating: steps left to undo
    Err    string // why it's compensating
}
type Log interface {
    Load(ctx context.Context, id string) (State, bool, error)
    Save(ctx context.Context, id string, s State) error
}
func NewMemLog() *MemLog

var ErrCompensated error
func Key(id, step string) string // "id/step"

type Saga struct {
    Steps               []Step
    Log                 Log
    Backoff, MaxBackoff time.Duration // defaults 100ms and 5s
}
func (s *Saga) Run(ctx context.Context, id string) error
```

### A refund saga with compensations {#s2-refund-saga}

Write `internal/saga/saga.go`. `Run` starts from the saved state, or a
fresh one:

- **Running:** call each step's `Do` with `Key(id, name)`. On success,
  `Next++` and save. On failure, if `ctx` is done, return its error
  without changing state: it was interrupted, not failed, and the next
  `Run` carries on. Otherwise switch to `Compensating` with
  `Next = failed step + 1` (so the failed step is undone too) and save.
- **All steps done:** save `Done` and return nil.
- **Compensating:** undo from step `Next-1` down to 0, retrying each
  `Undo` with backoff (100ms, 200ms, 400ms… up to `MaxBackoff`) until it
  succeeds or `ctx` ends, saving after each. Then save `Compensated`.
- **Compensated:** return an error wrapping `ErrCompensated` with the
  saved reason, every time `Run` is called again.

The test fakes count each effect by key. The crash test cancels the context
inside the bank step, right after the bank "refunds". Then it runs the saga
again. The bank step runs twice with the same key, and the refund happens
once.

```sh
go test -race ./internal/saga
```

---

## S3 · Finish and explain {#s3-finish-and-explain}

20 minutes.

Finish today's build step until its tests pass. Then answer the question out loud, as you would to a colleague or an interviewer. Take three or four minutes, then open the model answer to compare.

> An order service, a payment service and an inventory service must
> either all succeed or all be undone. Two-phase commit or a saga, and
> why?

??? note "Model answer"
    1. **A saga,** almost always, between services: each step commits
       locally and has a compensating action. A failure runs the
       compensations backwards.
    2. **Why not 2PC:** locks held across network calls, a coordinator
       whose failure blocks participants holding locks, and third-party
       APIs that can't prepare.
    3. **What you give up:** isolation. Intermediate states are visible, so
       make them explicit (`pending` statuses as semantic locks) and safe.
    4. **Make it survive failures:** save progress after each step. Give
       every call an idempotency key that's stable across retries.
       Compensate the step that failed too. Retry compensations until they
       succeed, and alert.
    5. **Order steps** so the hardest to undo (charging a card, shipping)
       come last.
    6. **Tools:** an orchestrator such as Temporal or Step Functions, or
       choreography through events with the outbox from Day 35.

## Wrap-up

Next: [Day 54 · Distributed rate limiting](day-54.md), which carries on from here.
