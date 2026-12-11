# Day 60 · System design: a distributed job queue and scheduler

Every company eventually builds or buys one: a system that runs jobs
later, on a schedule, or in the background, reliably, across many
machines. It's a favourite design prompt because it touches nearly
everything in Part 6: leases, at-least-once delivery, leader election,
partitioning and backpressure.

| | Session | What you do |
|---|---|---|
| S1 | [Learn](#s1-learn) | What a job queue promises. Leases, visibility timeouts and retries. Schedules and cron at scale |
| S2 | [Design](#s2-design) | A job queue with delayed and recurring jobs |
| S3 | [Finish and explain](#s3-finish-and-explain) | Present it out loud, then compare with the model answer |

**By the end of today** you can design a job system that never loses a job.
It runs each job at least once, with idempotent handlers. It fires cron
schedules exactly when due across replicas, and isolates a noisy tenant.

| You built in `payd` | Today it becomes |
|---|---|
| Leased webhook deliveries (Day 38) | Leased jobs with a visibility timeout |
| `FOR UPDATE SKIP LOCKED` in the outbox relay (Day 36) | How workers claim jobs from Postgres |
| Leader election with fencing (Day 46) | The one scheduler that turns cron entries into jobs |

---

## S1 · Learn {#s1-learn}

20 minutes. Read, and run the snippets that look surprising.

### What a job queue promises

A client **enqueues** a job (a type, a payload, maybe a run-at time and a
priority). **workers** claim jobs, run them and report success or
failure. The promises worth stating in an interview:

- **Durability:** an acknowledged enqueue is never lost.
- **At-least-once execution:** a job runs until it succeeds or runs out
  of attempts. Not exactly once: a worker can finish the work and die
  before reporting it, so **handlers must be idempotent**, keyed by job
  ID.
- **Delays and schedules:** "run at 09:00", "every hour".
- **Retries with backoff,** then a **dead-letter** state for humans.
- **Fairness and isolation:** one tenant enqueuing a million jobs doesn't
  starve the rest.
- **Visibility:** status per job, queue depth and age per queue.

Exactly-once is the trap to avoid promising. What you can offer is
"effectively once": at-least-once delivery plus idempotent effects.

### Leases, visibility timeouts and retries

A worker that claims a job holds a **lease** on it until a deadline (SQS
calls it the visibility timeout). If the worker finishes, it deletes or
marks the job. If it crashes, the lease expires and another worker takes
the job. Long jobs **heartbeat** to extend their lease. A worker whose
lease expired must not report success over the top of the new attempt:
attempt numbers act as fencing tokens (Day 46).

In Postgres, claiming is one statement:

```sql
UPDATE jobs SET state = 'running', lease_until = now() + interval '30 seconds',
                attempt = attempt + 1, worker = $1
WHERE id IN (
  SELECT id FROM jobs
  WHERE queue = $2 AND state IN ('ready', 'running') AND run_at <= now()
    AND (state = 'ready' OR lease_until < now())
  ORDER BY priority, run_at
  LIMIT 10
  FOR UPDATE SKIP LOCKED
)
RETURNING id, type, payload, attempt;
```

That carries a surprising amount of load (thousands of jobs a second).
Past that, a log-based system (Kafka) or a purpose-built queue takes
over, and per-job state lives in a separate store.

### Schedules and cron at scale

Recurring jobs need a **scheduler** that turns schedule entries into job
rows when they're due. Run it on every replica and each fires every schedule
N times. So either one scheduler leads (Day 46's lease), or you make each
firing unique. Insert the job with an ID derived from the schedule and the
due time (`nightly-settlement@2026-12-11T00:00Z`), under a unique
constraint. Then duplicates disappear. The second is simpler and survives a
leader pause.

Two more scheduler questions interviewers like: **missed runs** (the
scheduler was down at 02:00: run once on recovery, or all missed ones, or none? It's per schedule) and **time zones and DST** (store schedules with a zone, and a 02:30 job on a DST-skipping night needs a rule).

---

## S2 · Design {#s2-design}

20 minutes.

### The prompt {#s2-the-prompt}

> Design a background job system for a multi-tenant SaaS. Services
> enqueue jobs (send a report, re-index a merchant, charge a
> subscription) to run now, at a given time, or on a cron schedule.
> About 50 million jobs a day, from 10 ms to 30 minutes long. No job may
> be lost. A subscription must never be charged twice. One tenant's burst
> must not delay others.

1. **Requirements and numbers (4 min):** job types and durations,
   guarantees, 50M/day → per second, payload sizes, retention.
2. **API (2 min):** enqueue, schedule, cancel, status.
3. **Architecture (8 min):** storage, claiming, workers, the scheduler,
   retries, dead letters. Trace one delayed job and one cron job.
4. **Deep dives (6 min):** pick two: never charging twice. Tenant
   fairness. A 30-minute job on a worker that's being deployed. Scaling
   past one Postgres.

??? tip "Stuck? Hints, one at a time"
    1. The worker charged the card, then the pod was killed before it
       marked the job done. What runs next, and what stops a second charge?
    2. Tenant A enqueues 5 million jobs at 09:00. In what order do workers
       see jobs from tenants A and B?
    3. How does a deploy stop a worker without failing the 30-minute job
       it's halfway through?

---

## S3 · Finish and explain {#s3-finish-and-explain}

20 minutes.

Finish your design, present it in five minutes out loud, then open the model answer.

> Design a distributed job queue with delayed and recurring jobs that
> never loses a job and never runs a payment twice.

??? note "Model answer"
    <div class="illo" data-illo="job-queue"></div>

    **Requirements.** Enqueue now/at/cron. Durable once acknowledged.
    At-least-once execution with idempotent effects. Retries with
    exponential backoff, dead letter after N attempts. Per-tenant
    fairness. Job status API. p99 pickup delay under 1s for ready jobs.

    **Numbers.** 50M/day ≈ 600/s average, a few thousand per second at
    peak. Job rows ~1 KB: 50 GB/day of state if kept. Keep finished jobs
    for 7 days, partitioned by day and dropped whole.

    **Architecture.**

    1. **API service** writes jobs to Postgres (`jobs` table, partitioned by day, with a `(tenant, idempotency_key)` unique index so a retried
       enqueue doesn't create a duplicate job).
    2. **Workers** claim jobs with `FOR UPDATE SKIP LOCKED` and a lease,
       heartbeat for long jobs, and finish with
       `UPDATE … WHERE id = $1 AND attempt = $2` so a worker whose lease
       was taken over can't overwrite the newer attempt.
    3. **Retries:** failure sets `run_at = now() + backoff(attempt)` with
       jitter. Past the limit the job goes to `dead`, with an alert and a
       requeue tool.
    4. **Scheduler:** every replica runs it. Each due firing inserts a job
       with ID `schedule:due_time` under a unique constraint, so firings
       are never duplicated and a pause doesn't matter. Per-schedule
       policy for missed runs.
    5. **Fairness:** workers claim per tenant round-robin (a small
       `tenant_queues` table of tenants with ready work), with per-tenant
       concurrency caps. Or separate queues for the noisiest tenants.
    6. **Deploys:** workers stop claiming on `SIGTERM`, finish or
       checkpoint running jobs within the grace period, then exit. A long
       job that can't finish is released (lease dropped) to run again
       later, which is safe because handlers are idempotent.

    **Deep dive: never charging twice.** The job's ID is the
    idempotency key passed to the payment provider, and the handler
    records the charge in the same transaction that completes the job. A
    rerun finds the charge already recorded, or the provider returns the
    original result for the key.

    **Deep dive: past one Postgres.** Partition jobs by tenant across
    several databases with a directory, or move ready jobs to Kafka (one
    topic per queue, partitioned by tenant) with job state in a separate
    store. Delayed jobs then need a timer service: a time-bucketed table
    scanned by a leader, which publishes jobs when due.

    **Failures.** Database down: enqueues fail (clients retry with their
    keys), workers idle. Nothing lost. A worker dies: its leases expire,
    jobs rerun. A poison job: dead-lettered after N attempts, not retried
    forever. Clock skew between workers: leases use the database's
    `now()`, one clock.

    **Trade-offs.** Postgres keeps it simple and transactional up to a few
    thousand jobs a second. Kafka scales further but loses per-job
    operations (cancel, reschedule). Fairness by round-robin claiming
    costs a little throughput.

## Wrap-up

Next: [Day 61 · Live coding: concurrency problems under `-race`](day-61.md).
