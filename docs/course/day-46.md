# Day 46 · Leader election, leases and fencing tokens

Three `payd` replicas each run an outbox relay. `FOR UPDATE SKIP LOCKED`
stops them publishing a row twice, but not from publishing out of order.
Replica 2 can take the second batch and publish it before replica 1 finishes
the first. Today one replica becomes the relay's leader, using a lease, and
fencing tokens stop a leader that doesn't know it was replaced.

| | Session | What you do |
|---|---|---|
| S1 | [Learn](#s1-learn) | Why one leader. Leases: locks that expire. The paused leader and fencing tokens |
| S2 | [Build](#s2-build) | One outbox relay across many replicas |
| S3 | [Finish and explain](#s3-finish-and-explain) | Get the milestone's tests green, then the interview drill |

**By the end of today** only the replica holding the `outbox-relay` lease
publishes events, and another takes over within a lease term when it stops.
And you can explain why a lease alone isn't enough.

| C++ you know | Go you'll use today |
|---|---|
| `std::timed_mutex::try_lock_for` | A lease: a lock with an expiry that the holder must renew |
| A generation counter on an ABA-prone pointer | A fencing token: a number that only grows with each new holder |
| `std::jthread` with a `stop_token` | `context.WithCancel` handed to the leader's work, cancelled the moment leadership is in doubt |

---

## S1 · Learn {#s1-learn}

20 minutes. Read, and run the snippets that look surprising.

### Why one leader

Some work must happen in exactly one place at a time: publishing the
outbox in commit order, running a nightly settlement, assigning merchant
shards. Replicas can't just agree informally, because they fail and
messages get lost. You need **leader election**: a way for one replica
to become leader and the others to know it.

The usual tools: a consensus service (etcd, ZooKeeper, Consul), a
database row, or Kubernetes' `Lease` object, which is itself stored in
etcd. All of them give you the same primitive, a lease.

### Leases: locks that expire

A plain lock fails badly in a distributed system: if the holder crashes,
nobody can release it. A **lease** expires on its own after a TTL, so a
dead holder's lease lapses and another replica takes it.

The holder must renew well before expiry. `payd` renews every TTL/3. One
failed renewal still leaves two thirds of the lease to stop gracefully. The
rule is **step down as soon as a renewal fails**, not when the lease runs
out. A replica that can't reach the lease store can't prove it still leads.

In Postgres a lease is one row and one statement, made atomic by the
`ON CONFLICT` upsert, with the database's clock as the single source of
time:

```sql
INSERT INTO leases (name, holder, token, expires_at)
VALUES ($1, $2, 1, now() + $3::interval)
ON CONFLICT (name) DO UPDATE
SET holder     = excluded.holder,
    token      = leases.token + CASE WHEN leases.holder = excluded.holder
                                     AND leases.expires_at > now() THEN 0 ELSE 1 END,
    expires_at = excluded.expires_at
WHERE leases.holder = excluded.holder OR leases.expires_at <= now()
RETURNING token;  -- no row back: someone else holds it
```

Today's build uses an in-memory store with the same rules, so the tests
can run three replicas in one process.

### The paused leader and fencing tokens

<div class="illo" data-illo="fencing"></div>

Here's the trap. Replica A holds the lease and starts a write. Then it
pauses: a long GC, a VM migration, a laptop lid closing. The lease
expires, B takes it, and B starts writing. A wakes up mid-operation,
still certain it leads, and finishes its write. No amount of careful
renewing prevents this, because a paused process can't check anything.

The defence is at the resource, not the leader. Every new grant of the
lease carries a **fencing token**, a number larger than any before it.
The leader sends its token with every write, and the resource remembers
the largest token it has seen and refuses smaller ones. A's token 7
arrives after B's token 8 and is rejected. In Postgres that's a column
and a `WHERE fence_token <= $1` on the write.

!!! warning "Redis locks and fencing"
    A Redis `SET key value NX PX ttl` lock, or Redlock across several
    Redis instances, gives you a lease without a fencing token. Martin
    Kleppmann's critique of Redlock is exactly this scenario: for
    correctness, the resource has to check a token. For efficiency only
    (avoiding duplicate work that's harmless anyway), a plain lease is
    fine. Say which one you need.

---

## S2 · Build {#s2-build}

20 minutes.

You synced the tests for this stretch on [Day 44](day-44.md#s2-build). If Day 45 isn't green yet, finish it first.

### The API to implement

```go
// internal/lease
type Lease struct {
    Name, Holder string
    Token        uint64
    Expires      time.Time
}
var ErrHeld, ErrStaleToken error

type Store interface {
    Acquire(ctx context.Context, name, holder string, ttl time.Duration) (Lease, error)
    Release(ctx context.Context, name, holder string, token uint64) error
}
func NewMemStore() *MemStore

type Fence struct{ /* zero value ready */ }
func (f *Fence) Check(token uint64) error

func Run(ctx context.Context, s Store, name, holder string, ttl time.Duration,
    lead func(ctx context.Context, token uint64)) error

// internal/app: new Config fields
RelayLease    lease.Store
ReplicaID     string
RelayLeaseTTL time.Duration // default 10s
```

### One outbox relay across many replicas {#s2-one-outbox-relay}

Write `internal/lease/lease.go`, then teach `internal/app` to run the
relay under the lease.

- **`MemStore.Acquire`** grants a free or expired lease with the next token.
  It renews the same holder's live lease, **keeping its token**. It returns
  an error wrapping `ErrHeld` while another holder's lease is live. Tokens
  per name only grow, across expiries and releases. It reads `time.Now`, so
  the tests run it in a `synctest` bubble.
- **`Release`** ends the lease early, only for the current holder and
  token, and keeps the token so the next grant is larger.
- **`Fence.Check`** refuses a token smaller than the largest it has seen.
- **`Run`** campaigns every TTL/3. When it wins, it calls `lead` in a
  goroutine with a context it cancels as soon as a renewal fails, the
  token changes, or `ctx` ends. It waits for `lead` to return before
  campaigning again, and releases the lease on the way out (with
  `context.WithoutCancel`, since `ctx` is already done by then).
- **`app`:** with `RelayLease` set, `Serve` runs the relay inside
  `lease.Run` under the name `"outbox-relay"`, and the shutdown flush
  only drains the outbox if this replica is leading. Without it,
  everything works as before.

`TestRunStepsDownBeforeTheLeaseCanPassOn` cuts a leader off from the
store and checks that it stopped working before anyone else could take
the lease. `TestOnlyTheLeaseHolderRunsTheRelay` starts three whole `App`s
and counts which ones drain the outbox.

```sh
go test -race ./internal/lease ./internal/app
go test -race ./...   # the whole milestone
```

---

## S3 · Finish and explain {#s3-finish-and-explain}

20 minutes.

Finish today's build step until its tests pass. Then answer the question out loud, as you would to a colleague or an interviewer. Take three or four minutes, then open the model answer to compare.

> A scheduled job must run on exactly one of your service's replicas at a
> time. How do you build that, and what can still go wrong?

??? note "Model answer"
    **What's being tested.** Whether you know that "exactly one" is
    impossible to guarantee from the leader's side alone, and that the
    fix lives in the resource.

    **Senior-level outline.**

    1. **Elect with a lease** in a strongly consistent store: an etcd
       lease, a Kubernetes `Lease`, or a Postgres row updated atomically
       with the database's clock. The holder renews every third of the TTL
       and steps down the moment a renewal fails.
    2. **Hand the work a cancellable context** tied to leadership, and wait
       for it to stop before campaigning again, so one replica never runs
       the job twice at once.
    3. **What still goes wrong: the paused leader.** A GC pause or VM
       freeze longer than the TTL lets a second leader start while the
       first still believes it leads. No renewal logic fixes that.
    4. **Fencing tokens:** each grant gets a larger token, every write
       carries it, and the resource rejects tokens older than the largest
       it has seen. Then a stale leader can run, but can't do damage.
    5. **Make the work idempotent anyway.** Between "the job ran" and "we
       recorded that it ran", a crash means it runs again.
    6. **Trade-offs:** a short TTL fails over fast but risks flapping on a
       slow network. A long one means minutes without a leader after a
       crash. Releasing on graceful shutdown makes the common case fast.

    **Follow-ups to expect.** "Why not a Redis lock?" (no fencing token, and Redlock's safety depends on timing assumptions). "How does Kubernetes
    do it?" (client-go's `leaderelection` with a `Lease` object, the same
    renew-and-step-down loop).

## Wrap-up

The first milestone of Part 6 is done. You have replicas that show users
their own writes, clocks that order events across them, and one leader where
order matters.

Next: [Day 47 · Partitioning and consistent hashing](day-47.md).
