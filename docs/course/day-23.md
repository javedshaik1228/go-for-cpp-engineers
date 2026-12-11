# Day 23 · Routing and middleware

Today `payd` gets its rate limiter and middleware chain: authentication, request IDs, recovery from panics. In Go a middleware is just a function from handler to handler.

| | Session | What you do |
|---|---|---|
| S1 | [Learn](#s1-learn) | Routing with Go 1.22 patterns. Middleware is a function. The rate limiter that drifted. API keys and merchant isolation. … |
| S2 | [Build](#s2-build) | Rate limiter and middleware |
| S3 | [Finish and explain](#s3-finish-and-explain) | Get today's tests green, then answer one question out loud |

**By the end of today** the token-bucket limiter and the middleware are green, and you can write a middleware from memory.

---

## S1 · Learn {#s1-learn}

20 minutes. Read, and run the snippets that look surprising.

### Routing with Go 1.22 patterns

```go
mux := http.NewServeMux() // our own mux: never http.DefaultServeMux
mux.HandleFunc("POST /v1/payments", a.createPayment)
mux.HandleFunc("GET /v1/payments/{id}", a.getPayment)
mux.HandleFunc("POST /v1/payments/{id}/capture", a.capture)
```

A pattern is an optional method and a path. `{id}` matches one segment,
`{rest...}` the remainder, and `{$}` only the path ending in a slash. `GET`
also matches `HEAD`. `r.PathValue("id")` returns the segment, and
`r.Pattern` (Go 1.23) the pattern that matched. The right path with the
wrong method gets 405 and an `Allow` header. The most specific pattern wins
whatever the registration order, and conflicting patterns panic when
registered, so a bad route table fails at startup. `http.DefaultServeMux`
is a global that any package can register on (`net/http/pprof` does, S2),
and `http.ListenAndServe(addr, nil)` serves it.

### Middleware is a function

<div class="illo" data-illo="middleware-onion"></div>

A middleware is a function that wraps a handler. `Chain` nests them like an
onion: the first one listed is the outermost, and the order decides what
each layer can see.

??? info "What's happening"
    ```go
    type Middleware func(http.Handler) http.Handler

    func Chain(h http.Handler, mws ...Middleware) http.Handler {
        for i := len(mws) - 1; i >= 0; i-- {
            h = mws[i](h)
        }
        return h
    }
    ```

    `Chain(mux, A, B, C)` builds `A(B(C(mux)))`: the first is outermost.
    `payd`'s order, from `httpapi.New`:

    1. **`RequestID`** first, so every log line, a panic's included, has the ID.
    2. **`Observe`** (metrics, access log) sees the final status of everything
       inside: 401s, 429s, and the 500 `Recover` writes.
    3. **`Recover`** sits inside `Observe`, so a panic is still counted.
    4. **`Authenticate`** puts the merchant in the request context.
    5. **`RateLimit`** needs the merchant, so it comes last.

    === "C++"

        ```cpp
        using Handler = std::function<Response(const Request&)>;
        using Middleware = std::function<Handler(Handler)>;

        Middleware logging(Logger& log) {
            return [&log](Handler next) {
                return [&log, next](const Request& req) {
                    Response res = next(req);
                    log.info("{} {} {}", req.method, req.target, res.status);
                    return res;
                };
            };
        }
        ```

    === "Go"

        ```go
        func Logging(log *slog.Logger) Middleware {
            return func(next http.Handler) http.Handler {
                return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
                    start := time.Now()
                    next.ServeHTTP(w, r) // no Response comes back
                    log.Info("request", "method", r.Method, "path", r.URL.Path, "took", time.Since(start))
                })
            }
        }
        ```

    The shape is the same. The data flow isn't. A Go handler writes to `w`
    instead of returning a response, so a middleware that needs the status
    wraps the `ResponseWriter` (S4's `statusRecorder`). Values go down in the
    context under unexported key types, as on Day 16, and `r.WithContext(ctx)`
    returns a shallow copy of the request carrying the new context.

### The rate limiter that drifted

The first `ratelimit` was a textbook token bucket: a `float64` count per
key, refilled by `elapsed.Seconds() * rate` on each call. Under
`TestSustainedRate` (10 per second, burst 1, an attempt every 10ms for 10s
of fake time) it allowed 91 requests, not about 100. Ten refills of 0.1
don't make a token:

```go
var tokens float64
for range 10 {
    tokens += (10 * time.Millisecond).Seconds() * 10 // 10ms of refill at 10/s
}
fmt.Println(tokens, tokens >= 1) // 0.9999999999999999 false
```

Each token took 11 steps instead of 10. A C++ `double` drifts the same way,
and the fix isn't an epsilon. It's integers. The replacement is **GCRA**,
the generic cell rate algorithm from ATM traffic policing. Per key it keeps
one timestamp, the **theoretical arrival time** (TAT): when the bucket would
be full again with no more requests. With `interval = 1s / rate` and
`window = interval * burst`:

1. `tat = max(stored tat, now)`: a TAT in the past means a full bucket.
2. `next = tat + interval`: the TAT if this request passes.
3. If `next - now > window`, refuse. The client may retry after
   `next - now - window`. Otherwise store `next` and allow.

With `New(2, 5)`: interval 500ms, window 2.5s. Five requests at one instant
push the TAT to now + 2.5s. A sixth would make it 3s, so it's refused with
a `Retry-After` of exactly 500ms. It's a token bucket with different
bookkeeping: the tokens left are `(window - (tat - now)) / interval`, so
`next - now <= window` means "at least one token". The arithmetic is
`time.Time` and `time.Duration`, integer nanoseconds, so nothing
accumulates. The one float division happens once, in `New`. The same 1,000
attempts give 91 for the float bucket and 100 for GCRA.

!!! info "Internals"
    One timestamp per key and one comparison per request is why
    Redis-backed limiters often use GCRA: the state fits in a single key and
    the update in a single script (Day 32's stretch). An idle key whose TAT
    has passed carries no information, so a limiter keyed by IP can evict
    it freely.

### API keys and merchant isolation

`Authenticate` takes the key from `Authorization: Bearer <key>` with
`strings.CutPrefix` and calls Day 19's `Directory.Authenticate`: SHA-256 the
key, look up by hash, compare hashes in constant time. The lookup's timing
depends on the hash of what the client sent, never on a stored key.

- **One answer for every bad key.** Missing, unknown and wrong keys get the
  same 401 problem and `WWW-Authenticate: Bearer realm="payd"`. A directory
  failure is logged and answered with 503, so an outage doesn't look like
  bad credentials.
- **Isolation is in the repository.** `Repository.Get` takes the merchant
  ID, and `MemRepository` returns the same `ErrNotFound` for "doesn't exist"
  and "someone else's", so IDs can't be probed. No endpoint takes a merchant
  ID. The merchant comes from the key. `MemRepository` stores and returns
  copies, like returning by value instead of a reference into a container.

!!! tip "Production note"
    Invalid keys stop at `Authenticate`, before the per-merchant limiter,
    so the limiter never sees them, and each costs a SHA-256 and a lookup.
    A per-client-address limit at the edge (the load balancer, or a second
    `Limiter` in front of `Authenticate`) covers that flood.

### Panics, request IDs and the admin listener

- **`Recover`.** `net/http` recovers a panicking handler itself, logs it and
  closes the connection, so the client just sees EOF. `Recover` answers with
  a 500 problem and logs the value and `debug.Stack()`. It re-panics
  `http.ErrAbortHandler`, the documented way to abort a response. A panic
  in a goroutine the handler started still crashes the process (Day 16).
- **`RequestID`** reuses an incoming `X-Request-Id` only if it's at most 64
  characters of `[A-Za-z0-9_-]`. Anything else, such as a newline aimed at
  your log parser, is replaced by 12 random bytes in hex.
- **The admin listener** is a second server on `127.0.0.1:9090`:
  `/metrics`, `/livez`, `/readyz`, `/debug/pprof/`. pprof can dump the heap
  and burn CPU on demand, so `Admin` registers its handlers on its own mux.
  `import _ "net/http/pprof"` would register them on `DefaultServeMux` in
  `init`, one `ListenAndServe(addr, nil)` away from the internet. `main`
  warns if `-admin-addr` isn't loopback.
- **Readiness** is an `atomic.Bool` whose method value `ready.Load` goes to
  `Admin`. `/livez` only says the process runs. `/readyz` turns 503 at the
  start of shutdown so the load balancer stops sending traffic (Day 38).

---

## S2 · Build {#s2-build}

20 minutes.

You synced the tests for this stretch on [Day 22](day-22.md#s2-build). If Day 22 isn't green yet, finish it first.

### Rate limiter and middleware {#s4-rate-limiter-and-middleware}

Write `internal/ratelimit/ratelimit.go` (GCRA: a `Mutex` and a map of
TATs), then `internal/httpapi/middleware.go` and `problem.go`. The test
file also needs `Config`, `New`, `Admin` and `MaxBodyBytes`, and
`writeError` needs `errBadRequest` and `errTooLarge`, so stub `api.go`.

```sh
go test -race ./internal/ratelimit
go test -race -run TestRecover ./internal/httpapi
```

---

## S3 · Finish and explain {#s3-finish-and-explain}

20 minutes.

Finish today's build step until its tests pass. Then answer the question out loud, as you would to a colleague or an interviewer, in three or four minutes, and open the model answer to compare.

> How does a token-bucket rate limiter work, and how would you implement one in Go?

??? note "Model answer"
    1. **Tokens refill at a fixed rate, up to a burst size.** Each request
       spends one. A request with no token waits, or the server refuses it
       with HTTP 429.
    2. **Compute refills lazily** from the elapsed time since the last call, under a mutex, instead of running a ticker goroutine.
    3. **Use the monotonic clock** (`time.Since`), never wall-clock differences, or a clock change drifts the rate.
    4. **Per key:** one bucket per merchant in a map, with old buckets evicted. Across replicas you need a shared store such as Redis (Day 54).

## Wrap-up

Next: [Day 24 · JSON, clients and metrics](day-24.md), which carries on from here.
