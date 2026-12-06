# Day 8 · net/http, middleware and the REST API

Until today `payd` has been packages with tests. Today it becomes a service
you can curl. You write the payment service that takes a payment through
risk, the bank, the ledger and storage, then put a REST API in front of it:
Go 1.22 routes, hardened JSON, problem responses, and a middleware chain for
request IDs, metrics, panics, API-key auth and per-merchant rate limits.
`cmd/payd` wires it up with server timeouts and a loopback admin listener.
Underneath sit TCP deadlines, `io.Reader` composition, the server's
goroutine-per-connection model and the client's connection pool.

| | Session | What you do |
|---|---|---|
| S1 | [Concepts](#s1-concepts) | TCP and deadlines, `io` composition, the `net/http` server, routing, middleware, slog and metrics, the client pool |
| S2 | [Internals and gotchas](#s2-internals-and-gotchas) | Server timeouts, JSON hardening, the route label, a drifting rate limiter, auth, panics, connection reuse |
| S3 | [Build: the payment service](#s3-the-payment-service) | `payment.Service` and `MemRepository`: risk, bank, ledger, storage |
| S4 | [Build: rate limiter and middleware](#s4-rate-limiter-and-middleware) | `ratelimit.Limiter` (GCRA), the middleware chain, problem responses |
| S5 | [Build: routes, JSON and cmd/payd](#s5-routes-json-and-cmd-payd) | `httpapi.New` and `Admin`, then run `payd` and curl it |
| S6 | [Drill](#s6-drill) | A new `http.Client` per request, out loud |

**By the end of today** `go test -race ./...` is green, `go run ./cmd/payd`
takes payments on port 8080 and serves metrics and pprof on loopback port
9090, and you can explain why a new `http.Client` per request hurts, with
numbers.

| C++ you know | Go you'll use today |
|---|---|
| A Boost.Beast or Asio HTTP server | `net/http`: `http.Server`, `http.Handler`, one goroutine per connection |
| iostreams and `std::streambuf` | `io.Reader`, `io.Writer`, `bufio` |
| `SO_RCVTIMEO`, a `poll` timeout | `conn.SetReadDeadline`: an absolute instant, not a per-call timeout |
| `std::function` decorators around a handler | Middleware: `func(http.Handler) http.Handler` |
| spdlog | `log/slog` |
| prometheus-cpp | `github.com/prometheus/client_golang` |
| libcurl easy handles and their connection cache | `http.Client` and the pool in its `http.Transport` |

---

## S1 · Concepts {#s1-concepts}

20 minutes. Read, and run the snippets that look surprising.

### TCP and deadlines

`net.Listen` returns a `net.Listener`, and `Accept` a `net.Conn`: an
`io.Reader` and `io.Writer` with `Close` and deadlines. The idiom is one
goroutine per connection, written as blocking code. Sockets are
non-blocking underneath, and a `Read` with no data parks the goroutine on
the netpoller ([Day 5](day-05.md#s2-internals-and-gotchas)), not the thread.

=== "C++"

    ```cpp
    timeval tv{.tv_sec = 30};
    setsockopt(fd, SOL_SOCKET, SO_RCVTIMEO, &tv, sizeof tv); // each recv may wait 30s
    ssize_t n = recv(fd, buf, sizeof buf, 0);
    if (n < 0 && (errno == EAGAIN || errno == EWOULDBLOCK)) { /* timed out */ }
    ```

=== "Go"

    ```go
    _ = conn.SetReadDeadline(time.Now().Add(30 * time.Second)) // an instant: every Read until then
    n, err := conn.Read(buf)
    if errors.Is(err, os.ErrDeadlineExceeded) { /* timed out; also a net.Error with Timeout() true */ }
    ```

- **A deadline is an instant, not a duration.** It covers the pending call
  and every later one. Once it has passed, every `Read` fails at once until
  you set a new one; `time.Time{}` clears it. An idle timeout is "re-arm
  before each read". `SetDeadline` sets both directions.
- **Moving a deadline into the past from another goroutine unblocks a
  pending `Read`**, which is how you interrupt blocked I/O, where C++ would
  call `shutdown(2)`. Closing a listener is the only way to unblock `Accept`.

!!! info "Internals"
    `SetDeadline` makes no system call. It sets a runtime timer on the
    connection's poll descriptor (`runtime_pollSetDeadline`), and when it
    fires the netpoller wakes the parked goroutine with a timeout error.
    `SO_RCVTIMEO` is per call and lives in the kernel; a Go deadline is per
    connection and lives in the runtime.

The course repo has the smallest useful TCP server, using all of it:

```go title="examples/linesrv/linesrv.go"
--8<-- "examples/linesrv/linesrv.go"
```

From the course repo, `cd examples && go test -race ./linesrv` serves three
clients at once, checks that an idle connection is closed after 50ms, and
checks that shutdown doesn't wait for a client that never hangs up.
`Scanner.Buffer` caps a line at 64 KiB, so a client can't grow the buffer
without bound.

### io.Reader and io.Writer compose

```go
type Reader interface{ Read(p []byte) (n int, err error) }
type Writer interface{ Write(p []byte) (n int, err error) }
```

`net.Conn`, `*os.File`, a request body, `bytes.Buffer`, gzip streams and
hashes all implement them, and wrappers take one and return one:

```go
body := strings.NewReader(`{"amount":10000,"currency":"JPY"}` + strings.Repeat(" ", 100))
h := sha256.New()
tee := io.TeeReader(io.LimitReader(body, 33), h) // at most 33 bytes, all of them hashed
n, err := io.Copy(os.Stdout, tee)                // the destination could be a file or a socket
fmt.Printf("\n%d bytes, err=%v, sha256=%x...\n", n, err, h.Sum(nil)[:4])
```

```text
{"amount":10000,"currency":"JPY"}
33 bytes, err=<nil>, sha256=f9275b45...
```

Compared with iostreams: no format state, no locale, no `streambuf` to
subclass. A `Read` may return `n > 0` and an error together, so handle the
bytes first. `io.EOF` means "no more data", not failure; a stream that ends
mid-value reports `io.ErrUnexpectedEOF`. `io.Copy` hands off to `WriterTo`
or `ReaderFrom` when either side has one, and `*net.TCPConn.ReadFrom` uses
`splice` or `sendfile` on Linux.

### The net/http server

```go
type Handler interface {
    ServeHTTP(w http.ResponseWriter, r *http.Request)
}
```

`http.Server` runs the accept loop. Each HTTP/1.1 connection gets a
goroutine that parses its requests and calls your handler for each in turn;
HTTP/2 adds a goroutine per stream. Handlers run concurrently, so shared
state needs a lock, and blocking calls inside them are fine.

=== "C++"

    ```cpp
    // Boost.Beast: you own the accept loop, buffers, keep-alive and timeouts.
    asio::awaitable<void> session(beast::tcp_stream stream) {
        beast::flat_buffer buf;
        for (;;) {
            stream.expires_after(std::chrono::seconds(30));
            http::request<http::string_body> req;
            co_await http::async_read(stream, buf, req, asio::use_awaitable);
            auto res = handle(std::move(req));
            co_await http::async_write(stream, res, asio::use_awaitable);
            if (!res.keep_alive()) break;
        }
    }
    ```

=== "Go"

    ```go
    // net/http owns the accept loop, parsing, keep-alive and timeouts.
    func (a *api) getPayment(w http.ResponseWriter, r *http.Request) {
        m, _ := MerchantFrom(r.Context())
        p, err := a.svc.Get(r.Context(), string(m.ID), r.PathValue("id"))
        if err != nil {
            writeError(w, r, a.log, err)
            return
        }
        writeJSON(w, http.StatusOK, viewOf(p))
    }
    ```

- **`r.Context()`** is cancelled when the client's connection closes or
  `ServeHTTP` returns. Pass it to everything below the handler (Day 6).
- **`ResponseWriter` is a stream, not a return value.** Set headers, call
  `WriteHeader` once, then `Write`. A `Write` without `WriteHeader` sends
  200; header changes after `WriteHeader` are ignored.
- **`http.HandlerFunc`** is a function type with a `ServeHTTP` method, so
  any function or closure with the right signature is a `Handler`.

### Routing with Go 1.22 patterns

```go
mux := http.NewServeMux() // our own mux: never http.DefaultServeMux
mux.HandleFunc("POST /v1/payments", a.createPayment)
mux.HandleFunc("GET /v1/payments/{id}", a.getPayment)
mux.HandleFunc("POST /v1/payments/{id}/capture", a.capture)
```

A pattern is an optional method and a path. `{id}` matches one segment,
`{rest...}` the remainder, and `{$}` only the path ending in a slash; `GET`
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

    The shape is the same; the data flow isn't. A Go handler writes to `w`
    instead of returning a response, so a middleware that needs the status
    wraps the `ResponseWriter` (S4's `statusRecorder`). Values go down in the
    context under unexported key types, as on Day 6, and `r.WithContext(ctx)`
    returns a shallow copy of the request carrying the new context.

### Logs and metrics

```go
log := slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
log.Info("payd listening", "addr", addr)                                     // key-value pairs
log.LogAttrs(ctx, slog.LevelInfo, "request", slog.Int("status", rec.status)) // typed attributes
```

A `slog.Logger` is the front end and a `slog.Handler` the back end, like an
spdlog logger and its sinks; `LogAttrs` avoids boxing values into `any`. The
JSON handler writes a duration as integer nanoseconds:

```json
{"time":"2026-11-29T14:02:57.892553+05:30","level":"INFO","msg":"request","method":"GET","path":"/v1/balance","route":"GET /v1/balance","status":200,"duration":114291,"request_id":"d71f8c3b7108f9dadd9c700f"}
```

`http.Server` still logs through the old `log.Logger` (TLS handshake
errors, recovered panics), so `cmd/payd` bridges it with
`ErrorLog: slog.NewLogLogger(log.Handler(), slog.LevelWarn)`.

Metrics follow the RED method: Rate and Errors from a counter labelled by
route and status code, Duration from a histogram labelled by route.

```go
m.Requests.WithLabelValues(route, strconv.Itoa(rec.status)).Inc()
m.Duration.WithLabelValues(route).Observe(elapsed.Seconds())
```

The provided `internal/obs` registers them on a fresh `prometheus.Registry`
with the Go runtime and process collectors (`go_goroutines`, GC, memory),
and `Admin` serves it with `promhttp.HandlerFor`. Prometheus pulls: it
scrapes `/metrics` on its own schedule, the model prometheus-cpp's
`Exposer` follows too.

### The client side: one Client, one pool

```go
// One per downstream, built at startup and shared: both types are safe for concurrent use.
var bank = &http.Client{
    Timeout: 10 * time.Second, // a ceiling on the whole exchange, body included
    Transport: &http.Transport{
        MaxIdleConns:        100,
        MaxIdleConnsPerHost: 32, // the default is 2
        IdleConnTimeout:     90 * time.Second,
        TLSHandshakeTimeout: 5 * time.Second,
    },
}

resp, err := bank.Do(req) // req from http.NewRequestWithContext(ctx, ...): the caller's deadline
if err != nil {
    return err
}
defer func() {
    _, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10)) // drain, so the connection is reused
    _ = resp.Body.Close()
}()
```

- **The pool lives in the `Transport`**, not the `Client`. A `Client` with a
  nil `Transport` uses `http.DefaultTransport`, shared by the process.
- **The zero `Client`, and `http.DefaultClient`, have no `Timeout`.** A
  server that accepts and never answers holds your goroutine forever.
  `Client.Timeout` and the request's context both apply; the earlier wins.
- **A non-2xx status isn't an error**, as libcurl returns `CURLE_OK` for a
  500 unless you set `CURLOPT_FAILONERROR`. Check `resp.StatusCode`.

`payd` makes no outbound HTTP calls yet (the bank is in-process); the
webhook dispatcher on Days 12 and 13 will, and S6 is about this code.

---

## S2 · Internals and gotchas {#s2-internals-and-gotchas}

20 minutes.

### Server timeouts: zero means forever

<div class="illo" data-illo="server-timeouts"></div>

Every `http.Server` timeout defaults to zero, and zero means forever. Each
one bounds a different stretch of a connection, so set them all.

??? info "What's happening"
    Every `http.Server` timeout defaults to zero, and zero means no limit. A
    Slowloris client sends a header byte every few seconds; with no timeouts,
    each such connection holds a goroutine, a file descriptor and buffers for
    as long as the client likes. `cmd/payd` sets them all:

    | Field | `payd` | What it bounds | If zero |
    |---|---|---|---|
    | `ReadHeaderTimeout` | 5s | Reading the request line and headers | `ReadTimeout`'s value |
    | `ReadTimeout` | 10s | Reading the whole request, body included | No limit |
    | `WriteTimeout` | 30s | From the end of the headers until the response is written | No limit |
    | `IdleTimeout` | 120s | Waiting for the next request on a keep-alive connection | `ReadTimeout`'s value |
    | `MaxHeaderBytes` | 1 MiB | Request line plus headers | 1 MiB (`DefaultMaxHeaderBytes`) |

    `MaxHeaderBytes` repeats the default so the limit is visible in review. The
    admin server, on loopback, sets only `ReadHeaderTimeout`.

!!! tip "Production note"
    `WriteTimeout` doesn't stop your handler. It keeps running, its writes
    fail, and the client sees the connection drop. To bound the work, give
    the handler a deadline: `context.WithTimeout(r.Context(), d)` passed
    down, or `http.TimeoutHandler`, which replies 503 when time is up. A
    handler that needs longer can extend its own write deadline with
    `http.ResponseController`, as pprof's CPU profile does.

### JSON hardening

`encoding/json` is lenient by default: unknown fields are ignored, keys
match case-insensitively (`{"AMOUNT": 5}` fills `Amount`), a duplicate key
keeps the last value, and `Decode` reads one value and ignores what
follows. A typo like `"amout"` silently becomes "no amount". `decodeJSON`
wraps the body in `http.MaxBytesReader` (64 KiB), calls
`DisallowUnknownFields`, decodes, then insists the stream is over:

```go
if err := dec.Decode(v); err != nil {
    if errors.Is(err, io.EOF) {
        return nil // an empty body: every field is optional
    }
    if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
        return errTooLarge
    }
    return fmt.Errorf("%w: %v", errBadRequest, err)
}
if dec.More() { /* 400 */ }
if _, err := dec.Token(); !errors.Is(err, io.EOF) { /* 400 */ }
```

| Body | `Decode` | `More()` | `Token()` is `io.EOF` | Result |
|---|---|---|---|---|
| `{"amount": 1}` | ok | false | true | Accepted |
| (empty) | `io.EOF` | | | Accepted |
| `{"amount": 10` | `io.ErrUnexpectedEOF` | | | 400 |
| `{"amout": 1}` | unknown field | | | 400 |
| `{"amount": 1} {"amount": 2}` | ok | true | false | 400 |
| `{"amount": 1}}` | ok | false | false | 400 |
| Over 64 KiB | `*http.MaxBytesError` | | | 413 |

`More` only reports another element, so a stray `}` or `]` gets past it and
`Token` catches it. `errors.AsType` is new in Go 1.26: the generic
`errors.As`, returning the typed error and a bool instead of filling a
pointer, much like a `dynamic_cast` on an exception. Optional fields are
pointers, where C++ would use `std::optional`: `Capture *bool` is true when
absent, and `Amount *int64` is optional for a capture, required for a refund.

Errors go out as RFC 9457 problem details (`application/problem+json`,
with `type`, `title`, `status`, `detail`, `instance`). `writeError` is the
only code that knows both the domain errors and the status codes; anything
it doesn't recognize is logged in full and answered with a bare 500.

!!! example "Try it: a hardened JSON decoder"
    A size cap, unknown fields rejected, and exactly one value per body.
    Press **Run**, or **Edit** to change it first.

    ```go title="examples/tryit/day08-json/main.go"
    --8<-- "examples/tryit/day08-json/main.go"
    ```

### The route label, and why r.Pattern is empty

The route label must be the pattern (`GET /v1/payments/{id}`), never the raw
path: paths contain IDs, and every distinct label value is a new time
series. `r.Pattern` looks like the answer, but in `Observe` it's empty:

```go
outer := func(next http.Handler) http.Handler { // like Observe
    return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
        next.ServeHTTP(w, r)
        _, route := mux.Handler(r)
        fmt.Printf("outer: Pattern=%q mux.Handler=%q\n", r.Pattern, route)
    })
}
h := outer(withValue(mux)) // withValue passes r.WithContext(...) down, like Authenticate
```

```text
handler: Pattern="GET /v1/payments/{id}" id="pay_1"
outer: Pattern="" mux.Handler="GET /v1/payments/{id}"
```

`ServeMux.ServeHTTP` sets `Pattern` on the `*Request` it receives.
`Authenticate` passes down `r.WithContext(...)`, a copy, so the mux fills
in the copy and `Observe`'s `r` never changes. `Observe` asks the router
instead: `router.Handler(r)` repeats the match without modifying `r`, a
second cheap lookup. No match gives `""`, recorded as `"unmatched"`.

The rule: data flows down a middleware chain, never back up. To pass
something outward, carry it in the `ResponseWriter` wrapper, as
`statusRecorder` does for the status, or have the outer layer put a mutable
holder in the context for inner layers to fill.

!!! example "Try it: patterns, middleware and the empty r.Pattern"
    Go 1.22 routes, 405 with `Allow`, and the outer middleware asking the
    router for the route label. Press **Run**, or **Edit** to change it
    first.

    ```go title="examples/tryit/day08-routing/main.go"
    --8<-- "examples/tryit/day08-routing/main.go"
    ```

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
and the fix isn't an epsilon; it's integers. The replacement is **GCRA**,
the generic cell rate algorithm from ATM traffic policing. Per key it keeps
one timestamp, the **theoretical arrival time** (TAT): when the bucket would
be full again with no more requests. With `interval = 1s / rate` and
`window = interval * burst`:

1. `tat = max(stored tat, now)`: a TAT in the past means a full bucket.
2. `next = tat + interval`: the TAT if this request passes.
3. If `next - now > window`, refuse; the client may retry after
   `next - now - window`. Otherwise store `next` and allow.

With `New(2, 5)`: interval 500ms, window 2.5s. Five requests at one instant
push the TAT to now + 2.5s; a sixth would make it 3s, so it's refused with
a `Retry-After` of exactly 500ms. It's a token bucket with different
bookkeeping: the tokens left are `(window - (tat - now)) / interval`, so
`next - now <= window` means "at least one token". The arithmetic is
`time.Time` and `time.Duration`, integer nanoseconds, so nothing
accumulates; the one float division happens once, in `New`. The same 1,000
attempts give 91 for the float bucket and 100 for GCRA.

!!! info "Internals"
    One timestamp per key and one comparison per request is why
    Redis-backed limiters often use GCRA: the state fits in a single key and
    the update in a single script (Day 11's stretch). An idle key whose TAT
    has passed carries no information, so a limiter keyed by IP can evict
    it freely.

### API keys and merchant isolation

`Authenticate` takes the key from `Authorization: Bearer <key>` with
`strings.CutPrefix` and calls Day 7's `Directory.Authenticate`: SHA-256 the
key, look up by hash, compare hashes in constant time. The lookup's timing
depends on the hash of what the client sent, never on a stored key.

- **One answer for every bad key.** Missing, unknown and wrong keys get the
  same 401 problem and `WWW-Authenticate: Bearer realm="payd"`. A directory
  failure is logged and answered with 503, so an outage doesn't look like
  bad credentials.
- **Isolation is in the repository.** `Repository.Get` takes the merchant
  ID, and `MemRepository` returns the same `ErrNotFound` for "doesn't exist"
  and "someone else's", so IDs can't be probed. No endpoint takes a merchant
  ID; the merchant comes from the key. `MemRepository` stores and returns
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
  in a goroutine the handler started still crashes the process (Day 6).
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
  `Admin`. `/livez` only says the process runs; `/readyz` turns 503 at the
  start of shutdown so the load balancer stops sending traffic (Day 13).

### Connection reuse, measured

The S1 client rules, against a local `httptest` server that counts new
connections (`ConnState == StateNew`), on the author's machine:

| Client code | New TCP connections |
|---|---|
| One client, 100 sequential GETs, bodies drained | 1 |
| A new `&http.Client{}` per GET (nil `Transport`) | 1 |
| A new `&http.Transport{}` per GET | 100 |
| One client, 100 GETs, bodies closed but not read | 100 |
| 10 rounds of 50 concurrent GETs, default `MaxIdleConnsPerHost` (2) | 482 |
| The same with `MaxIdleConnsPerHost: 64` | 50 |

A new `Client` costs nothing; a new `Transport` is a new, empty pool. An
unread body can't be reused, since the next response would start in the
middle of it, so the transport closes the connection. With two idle
connections per host, 48 of every 50 are closed after each round and dialed
again in the next.

---

## S3–S5 · Build {#s3-s5-build}

About 60 minutes: one session per step below.

### Start

```sh
cd ~/code/payd
"$COURSE/scripts/sync-tests.sh" 08 . internal/obs internal/sim cmd/payd api
go get github.com/prometheus/client_golang@v1.25.0
go test ./...   # internal/sim, ratelimit, httpapi and cmd/payd don't build yet
```

The extra paths are **provided files**, copied in full: `internal/obs` (the
JSON logger and Prometheus metrics), `internal/sim` (a simulated bank and
rules checker that understand `tok_ok`, `tok_decline` and `tok_risky`),
`cmd/payd/main.go` and `api/openapi.yaml`. Read them; you don't write them.
You write `payment.Service` and `MemRepository`, `internal/ratelimit` and
`internal/httpapi`. `go get` pins the Prometheus client; run `go mod tidy`
once everything builds. If Day 7 isn't finished,
`"$COURSE/scripts/checkpoint.sh" 07 .` replaces your code with the Day 7
solution. Commit first: it overwrites files.

### The API to implement

The endpoints, wire format and statuses are on the [API](../capstone/api.md)
page and in `api/openapi.yaml`. The Go side:

```go
// internal/payment: Payment gains Source, Acquirer, AcquirerRef, RiskScore and FailureReason.
var ErrNotFound, ErrAcquirerUnavailable error

type RiskEvaluator interface { // *risk.Engine implements it
    Evaluate(ctx context.Context, req risk.Request) (risk.Decision, error)
}
type AuthRequest struct {
    IdempotencyKey, PaymentID, MerchantID string
    Amount                                money.Amount
    Source                                string
}
type AuthResult struct {
    Approved                         bool // a decline is a result, not an error
    Acquirer, Reference, DeclineCode string
}
type OpRequest struct { // capture, void or refund
    IdempotencyKey, PaymentID, Acquirer, Reference string
    Amount                                         money.Amount
}
type Acquirer interface { // wrap ErrAcquirerUnavailable when nothing happened
    Authorize(ctx context.Context, r AuthRequest) (AuthResult, error)
    Capture(ctx context.Context, r OpRequest) error
    Void(ctx context.Context, r OpRequest) error
    Refund(ctx context.Context, r OpRequest) error
}
type Repository interface {
    Create(ctx context.Context, p *Payment) error
    Get(ctx context.Context, merchantID, id string) (*Payment, error) // scoped by merchant
    Update(ctx context.Context, p *Payment) error
}

type Service struct {
    Risk     RiskEvaluator
    Acquirer Acquirer
    Ledger   ledger.Store
    Payments Repository
    Now      func() time.Time // nil means time.Now
}
type CreateRequest struct {
    MerchantID     string
    FeeBPS         int64 // basis points
    Amount         money.Amount
    Source         string
    Capture        bool   // authorize and capture in one call
    IdempotencyKey string // bank-side keys derive from it; defaults to the payment ID
}

func (s *Service) Create(ctx context.Context, req CreateRequest) (*Payment, error)
func (s *Service) Get(ctx context.Context, merchantID, id string) (*Payment, error)
func (s *Service) Capture(ctx context.Context, merchantID, id string, amount money.Amount, feeBPS int64, key string) (*Payment, error) // zero amount: all
func (s *Service) Void(ctx context.Context, merchantID, id, key string) (*Payment, error)
func (s *Service) Refund(ctx context.Context, merchantID, id string, amount money.Amount, key string) (*Payment, error)
func (s *Service) Balance(ctx context.Context, merchantID string) ([]money.Amount, error)

func Fee(a money.Amount, bps int64) (money.Amount, error) // half up; no intermediate overflow
func ReceivableAccount(acquirer string, c money.Currency) ledger.AccountID
func PayableAccount(merchantID string, c money.Currency) ledger.AccountID
func FeesAccount(c money.Currency) ledger.AccountID

type MemRepository struct{ /* unexported fields */ }

func NewMemRepository() *MemRepository

// internal/ratelimit
type Limiter struct{ /* unexported fields */ }

func New(rate float64, burst int) *Limiter                // panics if rate <= 0 or burst < 1
func (l *Limiter) Allow(key string) (bool, time.Duration) // false, and how long until a token

// internal/httpapi
const MaxBodyBytes = 64 << 10

type Config struct {
    Payments  *payment.Service
    Merchants *merchant.Directory
    Limiter   *ratelimit.Limiter
    Metrics   *obs.Metrics
    Logger    *slog.Logger
}

func New(cfg Config) http.Handler                         // the public API, middleware included
func Admin(m *obs.Metrics, ready func() bool) http.Handler // metrics, probes, pprof

type Middleware func(http.Handler) http.Handler

func Chain(h http.Handler, mws ...Middleware) http.Handler // the first is outermost
func RequestID() Middleware
func Observe(m *obs.Metrics, log *slog.Logger, router *http.ServeMux) Middleware
func Recover(log *slog.Logger) Middleware
func Authenticate(dir *merchant.Directory, log *slog.Logger) Middleware
func RateLimit(l *ratelimit.Limiter) Middleware // after Authenticate
func RequestIDFrom(ctx context.Context) string
func MerchantFrom(ctx context.Context) (merchant.Merchant, bool)
```

Rules the tests check:

- **`Fee`**: 300 bps of ¥10,000 is 300, of ¥17 is 1, of ¥16 is 0; 10,000 bps
  of `math.MaxInt64` is `math.MaxInt64`; outside 0 to 10,000 bps is
  `ErrInvalidAmount`. Account names are exactly `merchant:m42:payable:JPY`,
  `acquirer:a1:receivable:USD` and `revenue:fees:INR`. Day 3's payment
  tests still pass.
- **Create.** 201, a `pay_` ID, `Location: /v1/payments/{id}`, status
  `captured` (`capture` defaults to true). `GET` returns it, the balance is
  JPY 9,700 (¥10,000 less 3%), and the bank charged once.
- **Lifecycle.** With `"capture": false` it's `authorized`. Capture 4,000 →
  200 `captured`; again → 409; refund 1,500 → 201 `partially_refunded`;
  3,000 → 400 (2,500 left); 2,500 → 201 `refunded`; void → 409. Voiding an
  authorized payment → 200 `voided`. Errors are `application/problem+json`.
- **Declines.** `tok_risky` → 201 `declined`; `tok_decline` → 201 `failed`
  with a `failure_reason`; a bank failing every call → 503 with
  `Retry-After`.
- **Auth.** No key or a wrong one → 401 with `WWW-Authenticate` and type
  `https://payd.example/problems/unauthorized`. m77 reading or refunding
  m42's payment → 404, titled like a nonexistent ID.
- **Validation.** Malformed JSON, an unknown field, a wrong type, trailing
  data, an unknown currency, a zero or negative amount, a missing source →
  400; over `MaxBodyBytes` → 413. None reaches the bank.
- **Middleware.** `ratelimit.New(1, 2)`: two pass, the third gets 429 with
  `Retry-After: 1`, another merchant is unaffected. A valid `X-Request-Id`
  is echoed, one with a space or newline replaced. A panic → 500 problem,
  with the value and a stack in the log.
- **Metrics and admin.** `/metrics` has
  `payd_http_requests_total{code="201",route="POST /v1/payments"} 1`, the
  404 under `route="GET /v1/payments/{id}"`, a duration count and
  `go_goroutines`, and no raw path. `/livez` 200; `/readyz` 503 until ready,
  then 200; `/debug/pprof/` 200.
- **`ratelimit`** (synctest). Burst 5 at 2/s: five pass, the sixth is
  refused with exactly 500ms, one token returns after it, and after an hour
  exactly five pass. Keys are independent. 10/s, an attempt every 10ms for
  10s: 99 to 101 pass. 200 concurrent callers against burst 50: exactly 50.

### S3 · The payment service {#s3-the-payment-service}

Add the five fields to `Payment`, then write `internal/payment/service.go`
and `memrepo.go`. `Create` stores the payment, runs risk, authorizes, and
captures if asked. A risk or bank decline returns the payment and a nil
error: it exists either way. Capture and refund call the bank only for a
change the state machine allows, then post to the ledger: the bank owes
`amount`, the merchant is owed `amount - fee`, and `payd` keeps the fee.

```sh
go test -race ./internal/payment
go vet ./internal/sim   # the provided simulators build once payment's types exist
```

### S4 · Rate limiter and middleware {#s4-rate-limiter-and-middleware}

Write `internal/ratelimit/ratelimit.go` (GCRA: a `Mutex` and a map of
TATs), then `internal/httpapi/middleware.go` and `problem.go`. The test
file also needs `Config`, `New`, `Admin` and `MaxBodyBytes`, and
`writeError` needs `errBadRequest` and `errTooLarge`, so stub `api.go`.

```sh
go test -race ./internal/ratelimit
go test -race -run TestRecover ./internal/httpapi
```

### S5 · Routes, JSON and cmd/payd {#s5-routes-json-and-cmd-payd}

Fill in `api.go`: routes and the chain in `New`, `Admin`, the wire types,
six handlers, `decodeJSON` and `writeJSON`. Then make it green and run it.

```sh
go test -race ./...
go mod tidy
golangci-lint run
go run ./cmd/payd   # JSON logs on stderr; ++ctrl+c++ shuts it down
```

In a second terminal:

```sh
curl -s -H 'Authorization: Bearer payd_sk_test_dev_m42' \
  -d '{"amount":10000,"currency":"JPY","source":"tok_ok"}' localhost:8080/v1/payments
curl -s -H 'Authorization: Bearer payd_sk_test_dev_m42' localhost:8080/v1/balance
curl -s localhost:9090/metrics | grep '^payd_http_requests_total'
```

```text
{"id":"pay_01a2266f-…","status":"captured","amount":10000,"currency":"JPY","amount_captured":10000,"amount_refunded":0,"acquirer":"a1","risk":{"score":1},…}
{"balances":[{"amount":9700,"currency":"JPY"}]}
payd_http_requests_total{code="200",route="GET /v1/balance"} 1
payd_http_requests_total{code="201",route="POST /v1/payments"} 1
```

Flags: `-addr` (`127.0.0.1:8080`), `-admin-addr` (`127.0.0.1:9090`),
`-rate` (50 per second), `-burst` (100), and `-dev-api-key`
(`payd_sk_test_dev_m42`, for the built-in merchant m42). With `-rate 1
-burst 2`, 429s are easy to see.

**Stretch.** Put a second `Limiter`, keyed by client address and evicting
idle keys, in front of `Authenticate`. Or test that 100 calls through one
client reuse one connection, with `httptrace.ClientTrace`'s `GotConn` and
`GotConnInfo.Reused`. There are no course tests for either: write the test
first.

??? example "Today's tests"

    === "ratelimit_test.go"

        ```go
        --8<-- "solutions/day08/internal/ratelimit/ratelimit_test.go"
        ```

    === "api_test.go"

        ```go
        --8<-- "solutions/day08/internal/httpapi/api_test.go"
        ```

    === "service_test.go"

        ```go
        --8<-- "solutions/day08/internal/payment/service_test.go"
        ```

??? tip "Hint 1: Create, step by step"
    Store the payment before anything can fail: `newID("pay_")` from
    `uuid.NewV7()`, `New(...)`, set `Source`, `s.Payments.Create`. Default
    the key to `p.ID`. On `!d.Allow`, set `FailureReason`, `p.Decline`,
    `Update`, return `p, nil`. `Authorize` with `key + ":authorize"`; an
    error returns `nil, err` and leaves the payment `created` for a retry.
    On `!res.Approved`: `p.Fail`, `Update`, `p, nil`. Otherwise
    `p.Authorize`, `Update`, and `s.capture(...)` if `req.Capture`.

??? tip "Hint 2: capture, refund and the ledger"
    Validate before the bank: `capture` checks
    `Transition(p.Status, StatusCaptured)` and `p.checkAmount` first, and
    `Refund` dry-runs on a copy (`probe := *p`). A capture posts receivable
    `+amount`, payable `-(amount - fee)` and fees `-fee` (no fee posting
    when it's zero); a refund posts payable `+amount`, receivable `-amount`.
    Create the three accounts first, ignoring `ledger.ErrAccountExists`. For
    `Fee`, split the amount as `q*10000 + r`: `q*bps + (r*bps+5000)/10000`
    can't overflow when `bps <= 10000`.

??? tip "Hint 3: GCRA under one lock"
    `New`: `interval := time.Duration(float64(time.Second) / rate)` and
    `window := interval * time.Duration(burst)`. `Allow`: read `time.Now()`,
    lock, load the TAT, use `now` if it's missing or `tat.Before(now)`, and
    compute `next := tat.Add(interval)`. If `ahead := next.Sub(now)` exceeds
    `window`, return `false, ahead - window` and store nothing; otherwise
    store `next` and return `true, 0`.

??? tip "Hint 4: wrapping the ResponseWriter"
    `statusRecorder` embeds `http.ResponseWriter`, so `Header` passes
    through. Override `WriteHeader` to keep the first code and `Write` to
    record 200 if none was set, and add `Unwrap() http.ResponseWriter` so
    `http.ResponseController` still reaches `Flush` and the deadlines. In
    `Observe`, call `next`, then `_, route := router.Handler(r)`. `RateLimit`
    writes `Retry-After` as `math.Ceil(retry.Seconds())`.

??? success "Reference solution"

    === "service.go"

        ```go
        --8<-- "solutions/day08/internal/payment/service.go"
        ```

    === "memrepo.go"

        ```go
        --8<-- "solutions/day08/internal/payment/memrepo.go"
        ```

    === "ratelimit.go"

        ```go
        --8<-- "solutions/day08/internal/ratelimit/ratelimit.go"
        ```

    === "middleware.go"

        ```go
        --8<-- "solutions/day08/internal/httpapi/middleware.go"
        ```

    === "problem.go"

        ```go
        --8<-- "solutions/day08/internal/httpapi/problem.go"
        ```

    === "api.go"

        ```go
        --8<-- "solutions/day08/internal/httpapi/api.go"
        ```

Commit when it's green:

```sh
git add -A && git commit -m "Day 8: payment service, REST API, rate limiter, cmd/payd"
```

---

## S6 · Drill {#s6-drill}

20 minutes. Set the timer, answer out loud as if to an interviewer (aim
for 3–4 minutes), then open the model answer and compare.

> A service builds a new `http.Client`, with its own `http.Transport`, for
> every call to a partner API. Its p99 latency is high, and under load dials
> fail with `connect: cannot assign requested address`. What's going wrong,
> and how do you fix it?

??? note "Model answer"
    **What's being tested.** Whether you know where connection state lives
    in Go's HTTP client, what happens to a TCP connection after close, and
    the client-side timeouts, and whether you prove a fix.

    **Senior-level outline.**

    1. **The pool is in the `Transport`.** A new `Client` with a nil
       `Transport` shares `http.DefaultTransport` and reuses connections. A
       new `Transport` per call is a new, empty pool: every request pays a
       TCP handshake and, for HTTPS, a full TLS handshake. That's the p99.
    2. **The port errors.** Each new connection takes an ephemeral port. An
       abandoned `Transport` keeps its idle connection open (a fresh one has
       no `IdleConnTimeout`), and a connection the client closes (an unread
       body, an overflowing idle pool) holds its port in `TIME_WAIT` for 60
       seconds on Linux. At a few hundred dials a second, the roughly 28,000
       ports per destination (`ip_local_port_range` 32768 to 60999) run out:
       `EADDRNOTAVAIL`.
    3. **The fix.** One `Client` per downstream, built at startup and
       shared; it's safe for concurrent use. Tune the `Transport`:
       `MaxIdleConnsPerHost` (default 2) to the expected concurrency,
       `MaxConnsPerHost` as a cap, `IdleConnTimeout` below the server's
       keep-alive timeout, `TLSHandshakeTimeout`, `ResponseHeaderTimeout`.
    4. **Timeouts.** The zero `Client` and `http.DefaultClient` have none.
       Set `Client.Timeout` as a ceiling on the whole exchange, body
       included, and pass the caller's deadline with
       `http.NewRequestWithContext`; the earlier wins.
    5. **Bodies.** Always close `resp.Body`, and drain it first (bounded by
       `io.LimitReader`), or the connection can't return to the pool. Check
       `StatusCode`: a 500 isn't an `err`.
    6. **Even one client churns** with the default two idle connections per
       host: 50 concurrent callers opened 482 connections in 500 requests,
       and 50 with `MaxIdleConnsPerHost: 64`.
    7. **Prove it.** Count `StateNew` in a test server's `ConnState`, or use
       `httptrace.ClientTrace`'s `GotConn` and `GotConnInfo.Reused`; in
       production, `ss -s` for `TIME_WAIT` and a metric for new dials.

    **Follow-ups to expect.**

    - *"Why is `TIME_WAIT` on the client?"* It lands on whichever side
      closes first, and unread bodies and idle-pool overflow are client
      closes.
    - *"`Client.Timeout` or a context?"* Both. The timeout is a safety net
      for code that forgets a context; the context carries the caller's
      remaining budget, which is usually shorter.
    - *"What does HTTP/2 change?"* One connection multiplexes many streams,
      so one handshake serves many requests and reuse matters even more,
      and one busy connection can become the bottleneck.
    - *"Should the client retry?"* Only idempotent requests, or writes with
      an idempotency key the server honors (Day 9 and Day 11).

    **C++ comparison worth saying.** It's the libcurl lesson:
    `curl_easy_init` and `curl_easy_cleanup` per request throws away the
    handle's connection cache, and one handle (or a share handle) per
    destination keeps it. In Go, the thing to keep is the `Transport`.

    **Where it comes up.** "What's wrong with `http.DefaultClient`?" is a
    standard screen question ([quick-fire fundamentals](../interview/rapid-fire.md)),
    and the long version belongs to the microservices pillar on the
    [interview checklist](../interview/index.md). Security and networking
    teams such as HENNGE and Barracuda Networks list this day among their
    priorities in [target companies](../interview/companies.md), and
    payments teams ask the same question about calls to banks.

---

## Wrap-up

**Interview checklist items covered today:** the token-bucket rate limiter
from the live-coding item (with Day 7's cache and loader), and pprof on a
loopback admin listener, the first half of capturing and reading profiles
(Day 14 reads them). Server timeouts, middleware and client pooling feed
the microservices pillar. See the [interview checklist](../interview/index.md).

**Further reading** (all free and official):

- [`net/http` package docs](https://pkg.go.dev/net/http), especially
  `Server`, `ServeMux` and `Transport`
- [Routing Enhancements for Go 1.22](https://go.dev/blog/routing-enhancements)
- [`net`](https://pkg.go.dev/net) and [`io`](https://pkg.go.dev/io)
  package docs
- [Structured Logging with slog](https://go.dev/blog/slog) and the
  [`log/slog` package docs](https://pkg.go.dev/log/slog)
- [`encoding/json` package docs](https://pkg.go.dev/encoding/json)
- [RFC 9457: Problem Details for HTTP APIs](https://www.rfc-editor.org/rfc/rfc9457)
- Prometheus [instrumentation](https://prometheus.io/docs/practices/instrumentation/)
  and [naming](https://prometheus.io/docs/practices/naming/) practices, and
  the [`client_golang` docs](https://pkg.go.dev/github.com/prometheus/client_golang/prometheus)
- [Go 1.26 release notes](https://go.dev/doc/go1.26), for `errors.AsType`

**New rows for the [C++ → Go reference](../reference/index.md):**
Boost.Beast or Asio servers → `net/http`, one goroutine per connection;
`SO_RCVTIMEO` → `SetReadDeadline`, an absolute instant; `std::function`
handler decorators → `func(http.Handler) http.Handler`; spdlog →
`log/slog`; prometheus-cpp → `client_golang`; libcurl's connection cache →
one shared `http.Transport`.
