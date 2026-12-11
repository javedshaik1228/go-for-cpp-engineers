# Day 54 · Distributed rate limiting

`payd` limits each merchant to a rate with Day 23's token bucket, one per
replica. Run three replicas behind a load balancer and each merchant gets
three times its limit. Today the buckets move into Redis, shared by every
replica, and you decide what happens when Redis is the thing that's down.

| | Session | What you do |
|---|---|---|
| S1 | [Learn](#s1-learn) | Limits multiply with replicas. One bucket in Redis, atomically. Whose clock, and what if Redis is down |
| S2 | [Build](#s2-build) | A Redis token bucket shared by replicas |
| S3 | [Finish and explain](#s3-finish-and-explain) | Get today's tests green, then answer one question out loud |

**By the end of today** every replica spends from one bucket per merchant in
Redis, in one round trip. When Redis can't answer in time, each replica uses
its own share of the limit.

| C++ you know | Go you'll use today |
|---|---|
| A compare-and-swap loop on a shared counter | A Lua script: Redis runs it atomically, one at a time |
| Interface types for test doubles | A `Remote` interface so the fallback is testable without Redis |
| `std::chrono::microseconds` | `time.Duration.Microseconds()` for the script's integer times |

---

## S1 · Learn {#s1-learn}

20 minutes. Read, and run the snippets that look surprising.

### Limits multiply with replicas

A limiter in each process enforces its limit per process. With N
replicas and a load balancer spreading requests evenly, a merchant gets N
times the limit. With uneven spreading, anywhere from one to N times.
Autoscaling makes it worse: more replicas, more allowance, exactly when
the system is under load.

Three ways out, from simplest:

- **Divide the limit by N** in each replica. No shared state, but it's
  only right if traffic is spread evenly and N is known.
- **One shared bucket** in a fast store every replica can reach. Exact,
  and one network round trip per request.
- **Hybrid:** each replica takes a batch of tokens from the shared store
  and spends them locally. Fewer round trips, slightly less exact. Large
  API gateways do this.

`payd` takes the shared bucket, and keeps the first as its fallback.

### One bucket in Redis, atomically

GCRA (Day 23) needs one value per key, the theoretical arrival time,
read, compared and written. Done as separate `GET` and `SET` calls, two
replicas read the same value and both spend the last token: the classic
read-modify-write race, now across machines.

Redis runs a **Lua script atomically**: no other command runs while it does.
So the whole of GCRA goes into a script, and each request is one `EVALSHA`
round trip. go-redis's `Script.Run` sends the script's hash, and sends the
script itself only if Redis doesn't have it cached yet.

```lua
local t = redis.call('TIME')
local now = tonumber(t[1]) * 1000000 + tonumber(t[2])
local tat = tonumber(redis.call('GET', KEYS[1]) or '0')
if tat < now then tat = now end
local nxt = tat + tonumber(ARGV[1])                 -- interval, µs
if nxt - now > tonumber(ARGV[2]) then               -- window, µs
  return {0, nxt - now - tonumber(ARGV[2])}         -- refused, retry after
end
redis.call('SET', KEYS[1], string.format('%.0f', nxt), 'PX', math.ceil((nxt - now) / 1000) + 1)
return {1, 0}
```

Two details in it are worth an interview answer each:

- **`string.format('%.0f', nxt)`, not `tostring`.** Lua numbers are
  doubles. A microsecond timestamp has 16 digits, and `tostring` prints
  only 14 significant ones. The stored time would be rounded by up to a
  second.
- **The key expires** when its bucket would be full again, so idle
  merchants cost no memory.

### Whose clock, and what if Redis is down

The script reads **Redis's clock**, with `TIME`, not the caller's. Each
replica's clock is off by a little (Day 45). If each passed its own
`now`, a replica running fast would see buckets as fuller than they are.
One store, one clock.

Then the real design question: Redis is down, or slow. Options:

- **Fail closed:** refuse every request. Redis's outage becomes a full
  `payd` outage. Right for a limit that protects against fraud, wrong
  for one that protects capacity.
- **Fail open:** allow every request. Survives the outage, but a merchant
  can flood you exactly when a dependency is already struggling.
- **Fall back to a local limit:** each replica enforces its share,
  rate ÷ replicas. The total stays near the limit, and nothing depends on
  Redis being up. That's `payd`'s choice.

Whichever you choose, put a **tight timeout** on the Redis call: 50ms here.
A rate limiter that waits a second for Redis makes every request a second
slower. And count the fallbacks: a rising count is the early warning.

---

## S2 · Build {#s2-build}

20 minutes.

You synced the tests for this stretch on [Day 53](day-53.md#s2-build). If Day 53 isn't green yet, finish it first.

### The API to implement

```go
// internal/ratelimit
func NewRedis(rdb redis.Scripter, prefix string, rate float64, burst int) *Redis
func (r *Redis) Allow(ctx context.Context, key string) (bool, time.Duration, error)

type Remote interface {
    Allow(ctx context.Context, key string) (bool, time.Duration, error)
}
type Distributed struct {
    Remote  Remote
    Local   *Limiter      // this replica's share
    Timeout time.Duration // default 50ms
}
func (d *Distributed) Allow(key string) (bool, time.Duration)
func (d *Distributed) Fallbacks() int64

// internal/httpapi
type RateLimiter interface {
    Allow(key string) (bool, time.Duration)
}
// Config.Limiter and RateLimit now take a RateLimiter
```

### A Redis token bucket shared by replicas {#s2-redis-token-bucket}

Write `internal/ratelimit/redis.go`, then loosen the API's limiter type.

- **`NewRedis`** computes the interval (1s / rate) and window
  (interval × burst) like `New`, and panics on the same bad arguments.
- **`Redis.Allow`** runs the script above with the key under `prefix`,
  the interval and window in microseconds, and reads the two-integer
  reply with `Int64Slice`. Wrap Redis errors.
- **`Distributed.Allow`** has `Limiter.Allow`'s signature, so the HTTP
  middleware can take either. It calls the remote with a context that
  times out after `Timeout`. On any error it counts a fallback and asks
  the local limiter.
- **`internal/httpapi`:** add the `RateLimiter` interface and use it for
  `Config.Limiter` and `RateLimit`. `*ratelimit.Limiter` already satisfies
  it, so every existing test still compiles.

The Redis tests need a Redis: start the dev pod from [Day
28](day-28.md#get-a-database) and export
`TEST_REDIS_URL=redis://127.0.0.1:56379/15`. Without one they skip, and the
`Distributed` tests still run against a fake. One test fires 160 requests
from four "replicas" at once, at a burst of 50, and expects exactly 50
through. It fails if the script isn't one atomic operation.

```sh
go test -race ./internal/ratelimit ./internal/httpapi
```

---

## S3 · Finish and explain {#s3-finish-and-explain}

20 minutes.

Finish today's build step until its tests pass. Then answer the question out loud, as you would to a colleague or an interviewer. Take three or four minutes, then open the model answer to compare.

> Design a rate limiter for an API that runs on twenty servers. Each
> customer may make 100 requests a second.

??? note "Model answer"
    1. **Per-server limits multiply** by the number of servers, and drift
       with autoscaling and uneven load balancing. The limit has to be
       shared.
    2. **Algorithm:** a token bucket, stored as GCRA's single timestamp per
       customer, which allows a burst and a sustained rate with one value.
    3. **Shared state in Redis,** updated by a Lua script so the
       read-compare-write is atomic. One round trip per request. Keys expire
       when idle. Use Redis's clock, not each server's.
    4. **Failure policy:** a tight timeout on Redis, then fall back to a
       local bucket of 100 ÷ 20 per server. Count fallbacks and alert. Fail
       closed only where the limit is a security control.
    5. **Scale further:** shard customers across Redis nodes by key, or
       have servers lease batches of tokens to cut round trips.
    6. **Answer well:** return 429 with `Retry-After`, and include the
       limit headers so clients can pace themselves.

## Wrap-up

Next: [Day 55 · Backpressure, load shedding and timeout budgets](day-55.md), which carries on from here.
