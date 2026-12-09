# Day 57 · SLOs, error budgets and tracing across hops

With replicas, Redis, Raft and sagas, `payd` has more ways to fail than
any one person can watch. The last day of Part 6 is about deciding what
"working" means in numbers, alerting only when that's at risk, and
following one request across every hop it makes.

| | Session | What you do |
|---|---|---|
| S1 | [Learn](#s1-learn) | SLIs, SLOs and error budgets; Burn rates and alerts that mean something; Tracing across hops |
| S2 | [Build](#s2-build) | An SLO tracker and alert for `payd` |
| S3 | [Finish and explain](#s3-finish-and-explain) | Get the milestone's tests green, then the interview drill |

**By the end of today** `internal/slo` computes error budgets and burn
rates and fires the SRE workbook's multiwindow alerts, the same rules run
in Prometheus from `deploy/prometheus/slo-rules.yaml`, and you can define
an SLO for a service in an interview without hand-waving.

| C++ you know | Go you'll use today |
|---|---|
| A ring buffer indexed by `seq % N` | Time buckets indexed by `unixNano / size % len`, reset when reused |
| Sampling a counter at two points to get a rate | Prometheus's `rate()` over a window, and the same sums in Go |
| Passing a correlation ID through every call | W3C `traceparent`, carried by OpenTelemetry's propagators |

---

## S1 · Learn {#s1-learn}

20 minutes. Read, and run the snippets that look surprising.

### SLIs, SLOs and error budgets

- An **SLI** (indicator) is a measurement of what users experience, as a
  ratio of good events to all events: the share of API requests that
  didn't fail with a 5xx; the share answered within 300ms.
- An **SLO** (objective) is a target for an SLI over a window: 99.9% of
  requests succeed, over 30 days.
- An **SLA** is a contract with penalties, set looser than the SLO so you
  find out first.

The SLO's complement is the **error budget**: 99.9% over 30 days allows
0.1% of requests to fail, about 43 minutes of full outage. The budget
turns an argument into a rule: while there's budget left, ship features
and take risks; when it's spent, slow down and spend the time on
reliability. And 100% is never the target: it's unachievable, and every
extra nine costs ten times more than the last.

Choose SLIs as close to the user as you can measure: at the load
balancer, not inside the handler, because a request shed with a 503 or
lost in a crash never reaches your handler's metrics. In `payd`, shed
requests count against the budget: from the client's side, they failed.

### Burn rates and alerts that mean something

<div class="illo" data-illo="burn-rate"></div>

Alerting on "error rate above 1% for 5 minutes" pages for blips that
don't threaten the month and misses a slow leak that does. Alert on the
**burn rate** instead: how fast the budget is being spent, relative to
spending it exactly over the window. Burn rate 1 uses the whole budget in
30 days; 14.4 uses 2% of it in an hour.

The SRE workbook's recommendation, **multiwindow, multi-burn-rate**:

| Severity | Burn rate | Long window | Short window | Budget spent when it fires |
|---|---|---|---|---|
| Page | 14.4 | 1 hour | 5 minutes | 2% |
| Page | 6 | 6 hours | 30 minutes | 5% |
| Ticket | 1 | 3 days | 6 hours | 10% |

An alert fires only when **both** windows burn above the threshold: the
long window says the problem is big enough to matter, the short one says
it's still happening, so the alert clears minutes after a fix instead of
an hour later. A 10% error spike pages within about ten minutes; a slow
0.2% leak opens a ticket and lets everyone sleep.

### Tracing across hops

A `payd` refund now crosses the API, the saga runner, Redis, Postgres,
the bank's gRPC API and the broker. When it's slow, a log line per
service doesn't say where the time went. **Distributed tracing** does:

- Each unit of work is a **span** with a start, an end and attributes;
  spans form a tree under one **trace ID**.
- The trace context crosses each hop in a header, the W3C
  **`traceparent`**: `00-<trace id>-<parent span id>-<flags>`.
  OpenTelemetry's propagators inject it into outgoing HTTP and gRPC
  calls and extract it from incoming ones (`payd`'s `internal/obs` has
  done this since Day 27).
- **Asynchronous hops need it too.** An event that goes through the outbox
  and the broker loses the trace unless the `traceparent` is stored with
  the message and restored by the consumer, as a span link.
- **Sampling:** tracing every request is expensive. Head sampling decides
  at the start (1% of traces); tail sampling keeps every slow or failed
  trace, deciding at the end, in a collector.

Traces, metrics and logs answer different questions: metrics say
**that** the SLO is burning, traces say **where**, logs say **why**.
Put the trace ID in every log line and you can jump between them.

---

## S2 · Build {#s2-build}

20 minutes.

You synced the tests for this stretch on [Day 56](day-56.md#s2-build). If Day 56 isn't green yet, finish it first.

### The API to implement

```go
// internal/slo
type Objective struct {
    Name   string
    Target float64       // 0.999
    Window time.Duration // 30 days
}
func (o Objective) Budget() float64

func NewTracker(o Objective, size time.Duration) *Tracker
func (t *Tracker) Record(good bool)
func (t *Tracker) Add(good, bad uint64)
func (t *Tracker) ErrorRate(d time.Duration) float64
func (t *Tracker) BurnRate(d time.Duration) float64
func (t *Tracker) BudgetRemaining() float64

type Alert struct {
    Severity    string
    Long, Short time.Duration
    Burn        float64
}
var Alerts []Alert // the table above
func (t *Tracker) Firing(alerts []Alert) []Alert
```

### An SLO tracker and alert for `payd` {#s2-slo-tracker}

Write `internal/slo/slo.go`, then read the Prometheus rules you synced
yesterday.

- **Buckets:** `NewTracker` makes enough buckets of `size` to cover the
  window, in a slice used as a ring. An event at time `t` goes in bucket
  index `t.UnixNano() / size`, slot `index % len`. A slot holding an older
  index is reset before use, so old events fall out of the window by
  themselves.
- **`counts(d)`** sums the last `ceil(d / size)` bucket indexes up to now,
  counting a slot only if it holds that index.
- **`ErrorRate`** is bad over total (0 with no events); **`BurnRate`** is
  that divided by the budget; **`BudgetRemaining`** is
  `1 - bad / (budget × total)` over the whole window, negative when
  overspent.
- **`Firing`** returns each alert whose long **and** short windows both
  burn above its threshold.

The tests drive weeks of fake time in a `synctest` bubble: a bad deploy
at a burn rate of 100 must page after exactly 9 minutes and clear 10
minutes after it's rolled back, and a day of 0.2% errors must open the
ticket without paging.

Then read `deploy/prometheus/slo-rules.yaml`: recording rules for the
error ratio over 5m, 30m, 1h, 6h and 3d from `payd_http_requests_total`,
and the three alerts. If you have Prometheus's `promtool`, check it:

```sh
go test -race ./internal/slo
promtool check rules deploy/prometheus/slo-rules.yaml   # optional
go test -race ./...   # the whole milestone
```

---

## S3 · Finish and explain {#s3-finish-and-explain}

20 minutes.

Finish today's build step until its tests pass. Then answer the question out loud, as you would to a colleague or an interviewer, in three or four minutes, and open the model answer to compare.

> Define an SLO for a payments API, and tell me how you'd alert on it.

??? note "Model answer"
    **What's being tested.** Whether you can connect what users feel to
    numbers, and numbers to alerts that wake someone only when it matters.

    **Senior-level outline.**

    1. **SLIs from the user's side,** measured at the edge: availability
       (share of requests without a 5xx, shed requests included) and
       latency (share of payment requests under 500ms). Exclude client
       errors.
    2. **Targets:** 99.95% availability and 99% under 500ms over 30 days,
       below what the system achieves today so the budget is real, and
       above what the SLA promises.
    3. **Error budget policy:** while budget remains, ship; when it's gone,
       freeze risky changes and fix reliability. Agreed with product
       before the first incident, not during it.
    4. **Alerts on burn rate, multiwindow:** page when 2% of the month's
       budget goes in an hour (burn 14.4 over 1h and 5m) or 5% in six hours
       (6 over 6h and 30m); open a ticket at 10% in three days. Few pages,
       all real, and they clear soon after a fix.
    5. **Diagnosis:** dashboards per dependency, traces with `traceparent`
       across every hop (async ones included), trace IDs in logs.
    6. **Payments-specific:** a separate SLO for correctness (ledger
       reconciliation mismatches must be zero), because a fast, available
       API that loses money is not meeting its objective.

    **Follow-ups to expect.** "Why not alert on error rate > 1%?" (pages on
    harmless blips, misses slow burns). "How do you handle a dependency's
    outage?" (it still spends your budget; that's the argument for
    redundancy or for a looser SLO).

## Wrap-up

**Part 6 is done.** `payd` now runs as replicas that share a clock order,
elect leaders, spread merchants over a ring, replicate with quorums and
Raft, roll back across services, share a rate limit, shed load, find each
other by gossip and measure themselves against an SLO.

Next to be written: **Part 7 · Interview practice**, system design rounds,
a live concurrency round, a take-home and the `payd` walkthrough. Until
then, go through [the interview checklist](../interview/index.md) and the
[rapid-fire drills](../interview/rapid-fire.md).
