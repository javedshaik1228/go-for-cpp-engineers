# Day 45 · Time and order: Lamport and hybrid logical clocks

Two `payd` replicas each stamp events with `time.Now()`, and their clocks
disagree. Today is about why you can't order events across machines by
wall-clock time, and what logical clocks give you instead. Then you build
the hybrid logical clock that CockroachDB orders its transactions with.

| | Session | What you do |
|---|---|---|
| S1 | [Learn](#s1-learn) | Wall clocks lie. Happened-before and Lamport clocks. Hybrid logical clocks |
| S2 | [Build](#s2-build) | Ordering events across replicas |
| S3 | [Finish and explain](#s3-finish-and-explain) | Get today's tests green, then answer one question out loud |

**By the end of today** `internal/hlc` stamps events so that every effect
comes after its cause, even when a replica's clock steps backwards. And you
can explain why `time.Now()` can't do that.

| C++ you know | Go you'll use today |
|---|---|
| `std::chrono::steady_clock` vs `system_clock` | `time.Now()` carries both. `t.Sub` uses the monotonic part, `t.UnixNano()` only the wall part |
| A counter guarded by `std::mutex` | `Lamport`, the same thing with a rule for incoming messages |
| `std::max` | The built-in `max`, since Go 1.21 |

---

## S1 · Learn {#s1-learn}

20 minutes. Read, and run the snippets that look surprising.

### Wall clocks lie

Every server's clock drifts, and NTP corrects it, sometimes by stepping it
backwards. Clocks across a fleet typically agree to within a few
milliseconds, but nothing guarantees it. A VM paused for migration, a bad
NTP source or a leap-second smear can put one machine seconds off.

Go helps inside one process. `time.Now()` returns a value with a wall
reading **and** a monotonic reading. `t2.Sub(t1)` uses the monotonic one, so
a duration never goes negative when NTP steps the clock. That's
`steady_clock` and `system_clock` in one value. But the monotonic part means
nothing to another machine, and `t.UnixNano()`, which is what you'd send
over the wire, is the wall part only.

So "last write wins by timestamp" across replicas can lose the write that
really came last. And "sort the events by time" can put an effect before its
cause.

### Happened-before and Lamport clocks

Leslie Lamport's 1978 answer: forget real time, keep **causality**. Event A
*happened before* B in three cases. They're on the same machine in that
order. Or A is a send and B its receive. Or there's a chain of those between
them. Two events with no such chain are **concurrent**: neither could have
influenced the other.

A **Lamport clock** is a counter that respects this:

- Before each local event or send, add one.
- On receiving a message stamped `t`, set the counter to
  `max(counter, t) + 1`.

If A happened before B, then `L(A) < L(B)`. The reverse doesn't hold: a
smaller number doesn't mean "before", it may mean "concurrent". **Vector
clocks**, one counter per node, correct that and can detect concurrency.
Dynamo used them to find conflicting writes. The cost is a vector per value.

!!! example "Try it: three ways to stamp a message"
    Replica B's clock runs 300ms slow. Press **Run**, then make it fast
    instead.

    ```go title="examples/tryit/day45-clocks/main.go"
    --8<-- "examples/tryit/day45-clocks/main.go"
    ```

### Hybrid logical clocks

<div class="illo" data-illo="hlc"></div>

Lamport numbers order events but mean nothing to a human or to a query
like "payments in the last hour". A **hybrid logical clock** (HLC) keeps
both: a timestamp is a wall reading plus a small logical counter.

- **Now:** if the physical clock has moved past the last timestamp, use it
  with counter 0. Otherwise keep the last wall value and add one to the
  counter. So timestamps never go backwards, even when NTP steps the clock.
- **Update on receive:** take the largest of the local physical clock,
  the last timestamp and the message's timestamp. If the winning wall
  value came from the last timestamp or the message, bump the matching
  counter past it.

The result never runs ahead of the largest physical clock in the system, and
causality is preserved like Lamport. The price is a bound you must enforce.
If one node's clock is an hour fast, every node that hears from it moves its
timestamps an hour forward. So HLC implementations refuse a remote timestamp
more than a **maximum offset** ahead of their own clock, and treat it as a
broken node. CockroachDB's default offset is 500ms.

!!! info "And Spanner?"
    Google's TrueTime returns an interval, `[earliest, latest]`, guaranteed
    by GPS and atomic clocks to contain real time. A commit waits out the
    interval's width (a few milliseconds) before it's visible, so commit
    timestamps are in real-time order. Without that hardware, HLC plus a
    maximum offset is the practical choice.

---

## S2 · Build {#s2-build}

20 minutes.

You synced the tests for this stretch on [Day 44](day-44.md#s2-build). If Day 44 isn't green yet, finish it first.

### The API to implement

```go
// internal/hlc
type Lamport struct{ /* zero value ready */ }
func (l *Lamport) Tick() uint64
func (l *Lamport) Witness(remote uint64) uint64

type Timestamp struct {
    Wall    int64  // nanoseconds since the Unix epoch
    Logical uint32
}
func (t Timestamp) Compare(u Timestamp) int
func (t Timestamp) Less(u Timestamp) bool
func (t Timestamp) IsZero() bool
func (t Timestamp) String() string

var ErrClockSkew error
func New(now func() int64, maxOffset time.Duration) *Clock // now == nil: time.Now
func (c *Clock) Now() Timestamp
func (c *Clock) Update(remote Timestamp) (Timestamp, error)
```

### Ordering events across replicas {#s2-ordering-events}

Write `internal/hlc/hlc.go`. The tests inject a fake wall clock they can
move backwards, so `New` takes the physical clock as a function.

- **`Lamport`** is safe for concurrent use, and its zero value works.
  `Witness` never moves the counter backwards.
- **`Now` is strictly increasing**, even if the wall clock steps back:
  after a step back from 5000 to 4000 the next readings are `{5000 1}`,
  `{5000 2}`.
- **`Update`** follows the four cases: the physical clock wins. The
  message's wall wins (its counter plus one). Our last wall wins (our
  counter plus one). Or the walls tie (the larger counter plus one).
- **Skew:** with `maxOffset > 0`, a remote timestamp more than
  `maxOffset` ahead of the physical clock returns an error wrapping
  `ErrClockSkew` and leaves the clock alone.
- **`Compare`** orders by `Wall`, then `Logical`.

```sh
go test -race ./internal/hlc
```

---

## S3 · Finish and explain {#s3-finish-and-explain}

20 minutes.

Finish today's build step until its tests pass. Then answer the question out loud, as you would to a colleague or an interviewer. Take three or four minutes, then open the model answer to compare.

> Two services log events with timestamps from their own clocks, and the
> merged log sometimes shows a reply before its request. Why, and how
> would you order events correctly?

??? note "Model answer"
    1. **The clocks disagree.** NTP keeps them close, not equal, and can
       step them backwards. A reply stamped by a slow clock can carry a
       smaller time than its request.
    2. **Causality is what you want,** not wall time: a receive must come
       after its send. Lamport clocks give that with a counter and
       `max(local, remote) + 1` on receive.
    3. **Hybrid logical clocks** keep the timestamp close to wall time, so
       it's still readable and queryable, and add a logical counter that
       preserves causality.
    4. **Bound the skew:** reject timestamps too far ahead, or one bad
       clock drags everyone forward.
    5. **Concurrent events** have no true order. If you must detect them
       (conflicting writes), use vector clocks or version vectors.

## Wrap-up

Next: [Day 46 · Leader election, leases and fencing](day-46.md), which carries on from here.
