# Course plan, version 2: one hour a day, no finish line

All three phases are built: Parts 1 to 5 (days 1 to 43), Part 6 (days 44
to 57) and Part 7 (days 58 to 63).

## What changed from the plan in phase 1

- **Snapshots are per milestone, not per day.** A milestone (two to four
  days) has one tested snapshot, named for the day that finishes it: days 3,
  6, 9, 12, 15, 18, 21, 24, 27, 31, 34, 37, 40 and 43. You sync a milestone's
  tests on its first day, and each day makes its own share pass with
  `go test -run`, so every day still ends green. `course checkpoint` works on
  the milestone days and lists them when given another day. Cutting a
  snapshot for every day would have meant splitting functions across files
  for 29 in-between days, which is brittle for little gain.
- **The day list moved a little.** Old Day 1 became three days, not four,
  and the Postgres day became four, because it has a setup session of its
  own. Day 22's extra concurrency exercises moved to Part 7's live coding
  day. The current list is the [course overview](docs/course/index.md).


## What changes, in short

- **A day is one hour**: three 20-minute sessions with two 5-minute breaks,
  70 minutes in all. The timer stays the same.
- **No total day count.** The site stops saying "14 days" or "Day 7 of 14".
  Days are numbered steps you take at your own pace. Progress shows what
  you've done, never how much is left or how far behind you are.
- **The syllabus is rebuilt**, not just cut in half. The current material is
  spread over 43 lighter days (it was too dense at six topics per 20 minutes),
  then 14 new days on distributed systems and 6 on interview practice for
  startup and distributed-systems roles. 63 days in all, about 63 hours.
- **`payd` stays the capstone** and grows into a multi-replica system in the
  new part: leader election, sharding, replication, a saga, and a small Raft.

## The shape of a day

| Session | What you do |
|---|---|
| S1 · Learn | Two or three ideas, picture first, with the C++ comparison and the traps |
| S2 · Build | The day's build step, against the tests you synced |
| S3 · Finish and explain | Finish the step until the tests are green, then answer one question out loud and compare with the model answer |

Every day ends green: one milestone step a day, with its own tests and its
own solution snapshot to catch up from.

## The days

The "From" column says where the material comes from today ("new" is new).

### Parts 1 to 5 (built)

Days 1 to 43: the language (1 to 9), runtime and concurrency (10 to 21),
services (22 to 27), data (28 to 37) and running in production (38 to 43).
The [course overview](docs/course/index.md) lists every day with what you
learn and build.

### Part 6 · Distributed systems (built)

`payd` runs as several replicas from here on, in-process for tests. Five
milestones end on days 46, 49, 52, 55 and 57, and CI runs those snapshots
under the race detector and the linter with a real Postgres and Redis.

| Day | Learn | Build in `payd` |
|---|---|---|
| 44 | Consistency models, CAP and PACELC | Read-your-writes with a read replica |
| 45 | Time and order: Lamport and hybrid logical clocks | Ordering events across replicas |
| 46 | Leader election, leases and fencing tokens | One outbox relay across many replicas |
| 47 | Partitioning and consistent hashing | Sharding merchants across replicas |
| 48 | Rebalancing and hot keys | Moving a shard while it serves traffic |
| 49 | Replication and quorums (N, R, W) | A replicated key-value store with read repair |
| 50 | Raft, part 1: terms and elections | Leader election on a simulated network |
| 51 | Raft, part 2: log replication | Replicating commands |
| 52 | Raft, part 3: failures and deterministic testing | Partitions and crashes under `synctest` |
| 53 | Two-phase commit and sagas | A refund saga with compensations |
| 54 | Distributed rate limiting | A Redis token bucket shared by replicas |
| 55 | Backpressure, load shedding, timeout budgets | Shedding load before it cascades |
| 56 | Failure detection and membership | Heartbeats and a small gossip protocol |
| 57 | SLOs, error budgets, tracing across hops | An SLO dashboard and alert for `payd` |

### Part 7 · Interview practice (built)

Lighter days with no new syntax: you talk, sketch and code against a
problem, then compare with a model answer.

| Day | Practice |
|---|---|
| 58 | System design: a payments API at ten times the traffic |
| 59 | System design: a rate limiter and a notification service |
| 60 | System design: a distributed job queue and scheduler |
| 61 | Live coding: concurrency problems, solved under `-race` |
| 62 | Take-home: a small service from an empty folder, in three sessions |
| 63 | Debugging and the five-minute `payd` walkthrough |

## What changes on the site and in the tools

- **Pages.** 63 day pages in the three-session shape. Existing text, pictures
  and code move into the new days. Concept sections get room to breathe
  instead of being cut.
- **No day count anywhere**: the home page, the overview, the site
  description and the timer stop mentioning a total or a finish line. The
  overview groups days by part.
- **Progress.** The session strip shows three sessions. The sidebar keeps
  per-day ticks, with no "x of y days".
- **Tests and snapshots.** One tested snapshot per milestone, named for the
  day that finishes it; each day makes its share of the milestone's tests
  pass. `course sync` and `course checkpoint` work by day number.
- **Existing progress.** Progress saved in your browser is keyed to the old
  days. It will reset once, and the site will say so.
- **Interview drills.** The current drills become the S3 questions of the
  days that finish each milestone; the new days get new ones.
- **Checks.** Every snapshot builds, lints and passes its tests on Go
  1.26.11; the syntax lists are regenerated; the site builds strictly; the
  design audit passes.

## How I'd build it

This is several sessions of work, so in phases, each on a branch and merged
only when you say so:

1. **Restructure Parts 1 to 5** (days 1 to 43): the new day shape, no day
   count, the re-cut pages and snapshots. **Done.**
2. **Part 6**, distributed systems. **Done.**
3. **Part 7**, interview practice. **Done.** The live-coding problems and the take-home's
   reference and acceptance tests live in `examples/interview/`; Day 61's problems
   are also where Day 22's deferred concurrency exercises ended up.
