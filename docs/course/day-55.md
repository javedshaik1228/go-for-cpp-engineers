# Day 55 · Backpressure, load shedding and timeout budgets

The most common way a healthy service dies is success: more traffic than it
can serve. Latency climbs, and clients time out and retry. The retries add
load. A busy service becomes a dead one, and stays dead after the spike
passes. Today `payd` learns to say no early, cheaply and politely, and to
stop starting work that can't finish in time.

| | Session | What you do |
|---|---|---|
| S1 | [Learn](#s1-learn) | Why overload collapses. Shed early and cheaply. Deadlines across hops |
| S2 | [Build](#s2-build) | Shedding load before it cascades |
| S3 | [Finish and explain](#s3-finish-and-explain) | Get the milestone's tests green, then the interview drill |

**By the end of today** `payd`'s API serves a bounded number of requests at
once, and queues a few briefly. It answers the rest at once with 503 and
`Retry-After`. And you can explain why that keeps it alive.

| C++ you know | Go you'll use today |
|---|---|
| A counting semaphore (`std::counting_semaphore`) | A buffered channel of `struct{}`: send to take a slot, receive to give it back |
| `try_acquire_for` | `select` on the channel and a `time.Timer` |
| Propagating a deadline through call parameters | `context.Context` deadlines, which gRPC carries across the network |

---

## S1 · Learn {#s1-learn}

20 minutes. Read, and run the snippets that look surprising.

### Why overload collapses

**Little's law:** requests in the system = arrival rate × time each one
spends there. If `payd` serves 1000 requests a second at 50ms each, 50
are in flight. Push the arrival rate past what it can serve and the queue
grows without limit, so the time in the system grows without limit too.
Every request now waits behind all the others, and a server near 100%
utilization has latency that heads for infinity, not for "a bit slower".

Then the feedback loop. Clients time out after, say, two seconds. The
server keeps working on their abandoned requests anyway: **work done for
nobody**. The clients retry, adding load. Goodput, the requests that
finish in time to matter, falls toward zero while the server is 100%
busy. This is a **metastable failure**: it continues after the original
trigger has gone, because the retries sustain it.

### Shed early and cheaply

<div class="illo" data-illo="shed"></div>

The fix is to **refuse work you can't finish in time, as early as
possible**:

- **Cap the requests in flight.** A semaphore around the handler, sized to
  what the service can actually serve (measure it under load).
- **Queue a little, briefly.** A short queue absorbs bursts. A long one
  just adds latency. Give queued requests a timeout well under the
  clients'.
- **Refuse the rest at once** with 503 and `Retry-After`. A refusal costs
  microseconds. A well-behaved client backs off, and the clients that do
  get through are served fast.
- **Shed before expensive work.** `payd` sheds before authentication:
  under overload, even hashing an API key is work to avoid.

Real systems add two refinements:

- **LIFO queueing** under overload. The newest request is the one whose client is still waiting. Facebook found this cut tail latency sharply.
- **Adaptive limits** that adjust the cap from observed latency, like TCP congestion control (Netflix's concurrency-limits library).

Clients have their part too. They retry with exponential backoff and jitter,
and keep a **retry budget** (retries at most 10% of requests), so they can't
multiply load.

### Deadlines across hops

A request arriving with 30ms left before its client gives up shouldn't
start a 200ms database query. **Deadline propagation** means every hop
knows the time left:

- In Go, the deadline rides in the `context.Context`. gRPC sends it
  across the network as `grpc-timeout`, so the server's context has the
  client's deadline minus the time already spent.
- **Check the budget before expensive work:** if `time.Until(deadline)`
  is less than the work needs, fail fast.
- **Split the budget:** give a downstream call a fraction of what's left.
  Then one slow dependency can't spend it all, and leave nothing for a retry
  or the next call.

Without propagation, a backend keeps working long after the user has
left, which is exactly the "work done for nobody" that turns load into
collapse.

---

## S2 · Build {#s2-build}

20 minutes.

You synced the tests for this stretch on [Day 53](day-53.md#s2-build). If Day 54 isn't green yet, finish it first.

### Start

`cmd/payd` changes today: it builds the shared rate limiter when Redis is
configured and adds three flags (`-replicas`, `-max-in-flight`,
`-max-queue`). It's provided in full:

```sh
course sync 55 . cmd/payd
```

`cmd/payd/main.go` is replaced, so commit first if you changed it.

### The API to implement

```go
// internal/shed
var ErrOverloaded, ErrQueueTimeout, ErrNoBudget error

func New(maxInFlight, maxQueue int, queueTimeout time.Duration) *Limiter
func (l *Limiter) Acquire(ctx context.Context) (release func(), err error)
func (l *Limiter) InFlight() int
func (l *Limiter) Waiting() int
func (l *Limiter) Shed() int64

func Check(ctx context.Context, need time.Duration) error
func Share(ctx context.Context, fraction float64) (context.Context, context.CancelFunc)

// internal/httpapi
func Shed(l *shed.Limiter) Middleware // nil: sheds nothing
// Config.Shed *shed.Limiter, applied after Recover and before Authenticate
```

### Shedding load before it cascades {#s2-shedding-load}

Write `internal/shed/shed.go` and the middleware.

- **Slots** are a buffered channel with `maxInFlight` capacity. `Acquire`
  first tries a non-blocking send. If that works, it returns a release
  function that receives from the channel.
- **The queue** is a counter, not a data structure: increment it with
  `atomic.Int64.Add` and, if it's now over `maxQueue`, decrement it and
  refuse with `ErrOverloaded`. Otherwise wait in a `select` for a slot,
  the queue timeout (`ErrQueueTimeout`) or the caller's context, and
  decrement on the way out. Count refusals for `Shed`.
- **`Check`** returns `ErrNoBudget` if the context's deadline is closer
  than `need`. No deadline means no limit.
- **`Share`** returns a child context with `fraction` of the remaining
  time, or a plain cancelable child if there's no deadline.
- **`httpapi.Shed`** acquires a slot per request and releases it when the
  handler returns. When refused, it answers 503 with `Retry-After: 1` and
  an `overloaded` problem, unless the client has already gone, in which
  case it writes nothing.

```sh
go test -race ./internal/shed ./internal/httpapi
go test -race ./...   # the whole milestone
```

---

## S3 · Finish and explain {#s3-finish-and-explain}

20 minutes.

Finish today's build step until its tests pass. Then answer the question out loud, as you would to a colleague or an interviewer. Take three or four minutes, then open the model answer to compare.

> During a traffic spike your service's latency climbs, then it stops
> answering entirely and stays down after traffic returns to normal.
> What happened, and what would you build so it can't happen again?

??? note "Model answer"
    **What's being tested.** Whether you understand overload as a feedback
    loop, and can name defences on the server and the client.

    **Senior-level outline.**

    1. **Queues grew without bound.** Past capacity, every request waits
       behind the others (Little's law), so latency climbs for everyone.
    2. **Timeouts and retries closed the loop.** Clients gave up and
       retried. The server kept working on abandoned requests. Goodput fell
       to zero at 100% busy, and the retry load kept it there after the
       spike: a metastable failure.
    3. **Server side:** cap concurrency, keep queues short with a wait
       timeout, refuse the excess immediately with 503 and `Retry-After`,
       shed before expensive work, and prioritise (health checks and paying
       traffic over batch jobs).
    4. **Deadlines:** propagate them (context, `grpc-timeout`), check the
       remaining budget before starting work, and give downstream calls a
       share of it.
    5. **Client side:** exponential backoff with jitter, a retry budget,
       and circuit breakers (Day 25) so a struggling dependency gets room to
       recover.
    6. **Verify it:** load-test past capacity and watch goodput, not just
       latency. Alert on the shed count.

    **Follow-ups to expect.** "How do you pick the limit?" (load-test to
    find the knee in the latency curve, or adapt it from measured latency).
    "Why not autoscale?" (scaling takes minutes, while shedding works in milliseconds and keeps you alive until it arrives).

## Wrap-up

The fourth milestone is done. You have refunds that hang together across
systems, a rate limit that holds across replicas, and a service that
degrades instead of collapsing.

Next: [Day 56 · Failure detection and membership](day-56.md).
