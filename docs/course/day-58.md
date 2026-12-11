# Day 58 · System design: a payments API at ten times the traffic

Part 7 is practice. No new code to learn. Instead, the rounds that decide
offers at startups and infrastructure teams, done against a clock with
a model answer to compare. Today: the system design round, with the
system you know best. A new merchant will bring ten times `payd`'s
traffic in three months. What changes?

| | Session | What you do |
|---|---|---|
| S1 | [Learn](#s1-learn) | How a design round is scored. The 45-minute shape. Numbers you should know |
| S2 | [Design](#s2-design) | `payd` at ten times the traffic, on paper, against the clock |
| S3 | [Finish and explain](#s3-finish-and-explain) | Present it out loud in five minutes, then compare with the model answer |

**By the end of today** you've run a design round end to end, with a system
you can defend in depth. And you have a shape to reuse for any prompt:
requirements, numbers, API, data, architecture, deep dives, failures,
trade-offs.

| What a C++ systems interview asks | What a backend design round asks |
|---|---|
| Cache lines, allocations, lock contention in one process | The same questions one level up: hot partitions, round trips, contention on a row |
| "How fast is this loop?" | "How many machines, and which one runs out first?" |
| Undefined behaviour | Undefined failure modes: what happens when each box disappears |

---

## S1 · Learn {#s1-learn}

20 minutes. Read, and run the snippets that look surprising.

### How a design round is scored

Interviewers grade the conversation, not the diagram. The rubric at most
companies has four parts:

- **Requirements and scope.** Did you ask before drawing? Which features
  are in, which are out, and what are the numbers?
- **A design that works.** Boxes that each have a job, data that lives
  somewhere, a request you can trace end to end.
- **Depth where it matters.** Two or three detailed looks at the parts that
  are actually hard for this problem, not a tour of every box. For payments,
  those are money correctness and idempotency.
- **Trade-offs and failure.** What did you give up, and what happens when
  each component fails? Seniors volunteer this before being asked.

A strong candidate also **drives**: states a plan, keeps time, and checks
in. For example: "I'll go deeper on the ledger, unless you'd rather see the
webhook path." Silence while drawing, or waiting to be led, scores lower
than a simpler design talked through well.

### The 45-minute shape

| Minutes | Step | What you produce |
|---|---|---|
| 0–5 | Requirements | Functional list, non-functional targets (latency, availability, consistency), what's out of scope |
| 5–10 | Numbers | Requests per second at peak, storage per year, read/write ratio, the one number that drives the design |
| 10–15 | API and data | The main endpoints, the main tables or records and their keys |
| 15–25 | Architecture | Boxes and arrows. Trace one request through |
| 25–40 | Deep dives | Two or three of the hard parts, chosen by you or the interviewer |
| 40–45 | Failures and trade-offs | What breaks, what you'd do next, what you'd measure |

Write the requirements and numbers on the board and leave them there: you
point at them for the rest of the round.

### Numbers you should know

Back-of-the-envelope arithmetic decides designs, so carry a few numbers:

| Thing | Rough cost |
|---|---|
| Main memory reference | 100 ns |
| Read 1 MB sequentially from SSD | 1 ms (roughly 1 GB/s) |
| Round trip within a data centre | 0.5 ms |
| Round trip across a continent | 50–80 ms. Across an ocean, 100–150 ms |
| A Postgres primary on good hardware | 5–20k simple writes/s. Reads scale with replicas |
| A Redis instance | 100k+ simple operations/s |
| A Kafka partition | Tens of MB/s. Scale by adding partitions |
| A Go HTTP service instance | Thousands of requests/s per core for light handlers |
| Seconds in a day | 86,400. Call it 100,000 |

Peak is typically 3 to 10 times the daily average. Payments peak harder on
sale days. "1 million payments a day" is about 12 a second on average and
perhaps 100 at peak: one Postgres handles that. Ten times more is where
today's question starts to bite.

!!! tip "Say the arithmetic out loud"
    "Ten million payments a day is about 120 a second on average. With a 10x
    sale-day peak that's 1,200 a second. Each payment is about 6 writes
    (payment row, ledger entries, outbox, idempotency key), so 7,000 writes
    a second. That's near one primary's ceiling, so writes are the first
    thing to scale." That paragraph is worth more than any box.

---

## S2 · Design {#s2-design}

20 minutes. Paper or a whiteboard tool. Set a timer and stick to the
shape above.

### The prompt {#s2-the-prompt}

> `payd` handles about 1 million card payments a day for a few hundred
> merchants, peaking at 150 payments a second. It runs on two `payd`
> replicas and one Postgres primary with a replica. A large marketplace
> signs next quarter and will bring ten times the volume, with peaks of
> 1,500 payments a second during sales. Most of it is one merchant. Design
> `payd` for that load. Keep the API the same.

Work through it in order:

1. **Requirements (3 min).** Write the functional ones you'll keep
   (create, capture, refund, webhooks, balances) and the non-functional
   ones: p99 latency, availability target, and the consistency the ledger
   needs. Name what's out of scope.
2. **Numbers (4 min).** Peak writes per second, what a payment costs in
   writes and in bank round trips, storage growth per year. Find the
   bottleneck.
3. **Architecture (8 min).** Draw today's `payd` first, then change only
   what the numbers force. Trace one payment through.
4. **Deep dives (5 min).** Pick two: the ledger under one hot merchant,
   idempotency across replicas, the bank's own limits, webhooks at 10x.

??? tip "Stuck? Hints, one at a time"
    1. Which single row does every payment for the marketplace touch?
    2. The bank is slower than you are. What does 1,500 payments a second
       times 300ms of bank latency mean for concurrency?
    3. What in `payd` today is per replica and silently multiplies with
       more replicas?

---

## S3 · Finish and explain {#s3-finish-and-explain}

20 minutes.

Finish your design until every box has a job. Then present it out loud, as you would to an interviewer, in five minutes, and open the model answer to compare. Score yourself against the rubric in S1.

> Walk me through how you'd take `payd` to ten times its traffic, most of
> it from one merchant.

??? note "Model answer"
    <div class="illo" data-illo="payd-10x"></div>

    **Requirements.** Same API. p99 under 400ms excluding the bank.
    99.95% availability. The ledger is strongly consistent (no double
    spend, no negative merchant balance). Webhooks at least once, within a
    minute. Out of scope: new payment methods, multi-region active-active.

    **Numbers.** 1,500 payments/s at peak × about 6 writes each ≈ 9,000
    writes/s, past a comfortable single primary. Bank latency around 300ms
    means 1,500 × 0.3 ≈ 450 authorizations in flight at once. Storage:
    10M payments/day × ~2 KB across tables ≈ 20 GB/day, 7 TB/year: plan
    partitions by month and archive.

    **Architecture, changing only what the numbers force:**

    1. **Stateless `payd` scales out** behind the load balancer: 10 to 20
       replicas. What was per replica must become shared: the rate limit
       moves to Redis (Day 54), idempotency keys are already in Postgres,
       the outbox relay runs on one leader (Day 46).
    2. **Partition the data by merchant.** Several Postgres primaries,
       merchants assigned by a directory table (not a hash ring: we want to
       move the marketplace by hand). Every payment touches one partition,
       so there are no cross-partition transactions. Range-partition the
       big tables by month inside each.
    3. **The hot merchant is the real problem.** Every payment posts to the
       marketplace's balance account: one row, row-locked per posting.
       That caps it at a few hundred postings a second. Fix: split its
       balance into N **sub-accounts** (Day 48's hot-key split), post to
       one chosen by payment ID, and sum them to read the balance.
       Overdraft checks use a reservation per sub-account.
    4. **Bank concurrency.** 450 in flight per acquirer needs pooled gRPC
       connections, per-acquirer bulkheads (Day 39) so one slow bank can't
       starve the rest, and the circuit breakers already in place. Ask the
       banks for their limits: they're often the true ceiling.
    5. **Events at 10x.** The in-process broker becomes Kafka, partitioned
       by merchant so each merchant's events stay ordered. The outbox
       relay publishes to it. Webhook delivery scales by consumer group.
    6. **Load shedding and per-merchant limits** (Day 55) so the
       marketplace's sale can't take down every other merchant.

    **Deep dive: idempotency across replicas.** The key is stored in the
    same Postgres transaction as the payment, in the merchant's partition,
    with a unique constraint. A retry on any replica finds it. In-flight
    duplicates get 409 from the recovery-point state machine (Day 33).

    **Failures.** A partition's primary fails: its merchants fail writes
    for the failover time (seconds with managed Postgres), others are
    unaffected, which is a real benefit of partitioning. Redis fails: rate
    limits fall back to local shares. Kafka slows: the outbox absorbs it,
    webhooks lag, payments don't. A bank fails: breaker opens, route to the
    secondary acquirer.

    **Trade-offs to volunteer.** Directory-based placement costs a lookup
    (cached) but allows moving one merchant. Sub-accounts make balance
    reads a sum. Kafka adds operational weight. Justified only at this
    volume. What I'd measure first: lock wait time on the marketplace's
    rows, and bank latency percentiles.

    **What a strong answer shows.** The arithmetic led to the design.
    The hot merchant was found and fixed. Everything per replica was
    noticed and moved. Each failure has a blast radius.

## Wrap-up

Next: [Day 59 · System design: a rate limiter and notifications](day-59.md).
