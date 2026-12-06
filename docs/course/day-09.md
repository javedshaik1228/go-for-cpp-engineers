# Day 9 · gRPC, circuit breakers and retries

Until today `payd`'s bank and risk checks lived in the same process. Today
they move into separate services over gRPC: you define the contracts in
Protobuf, generate the Go bindings with `buf`, wire OpenTelemetry tracing and
default deadlines into unary interceptors, and put each bank behind an
atomic circuit breaker and a router that knows when retrying is safe and when
failing over would charge a customer twice.

| | Session | What you do |
|---|---|---|
| S1 | [Concepts](#s1-concepts) | Protobuf and `buf`, gRPC clients and servers, interceptors, deadlines, status codes, backoff and jitter, circuit breakers, OpenTelemetry |
| S2 | [Internals and gotchas](#s2-internals-and-gotchas) | Why `Authorize` is never hedged, error classification, two `%w` verbs, `grpc.NewClient`, monotonic breakers, metadata copies, `GracefulStop` |
| S3 | [Build: circuit breaker and error vocabulary](#s3-circuit-breaker-and-error-vocabulary) | `breaker.Breaker` on atomics, `ErrOutcomeUnknown`, `504` problem mapping |
| S4 | [Build: acquirer client and router](#s4-acquirer-client-and-router) | `acquirer.Client`, `Router`, full-jitter `Backoff`, `bufconn` tests |
| S5 | [Build: gRPC risk checker, tracing and simulators](#s5-grpc-risk-checker-tracing-and-simulators) | `risk.GRPC`, `obs` interceptors, 5-process smoke test with fault injection |
| S6 | [Drill](#s6-drill) | Why hedge risk checks but never a charge, out loud |

**By the end of today** `go test -race ./...` is green, `payd` talks to two
hedged `sim risk` processes and two failover `sim acquirer` processes over
gRPC with W3C trace propagation, killing bank `a1` trips its breaker after
five failures and routes payments to `a2`, and you can defend the asymmetry
between hedging reads and retrying writes out loud.

| C++ you know | Go you'll use today |
|---|---|
| `protoc` in CMake, `grpc::Service` | `buf` plus `go tool protoc-gen-go` and `protoc-gen-go-grpc` |
| Override pure virtual RPCs; adding an RPC breaks subclasses | Embed `Unimplemented*Server`: new RPCs return `Unimplemented` |
| `grpc::ClientContext::set_deadline` | `context.WithTimeout` passed into the RPC (sent as `grpc-timeout`) |
| `grpc::experimental::Interceptor` | `grpc.UnaryClientInterceptor` and `grpc.UnaryServerInterceptor` |
| `grpc::Channel` | `*grpc.ClientConn` from `grpc.NewClient` (lazy, multiplexed HTTP/2) |
| `std::atomic` state machine with `compare_exchange_weak` | `atomic.Int32`, `atomic.Int64`, `atomic.Bool` with `CompareAndSwap` |
| OpenTelemetry C++ SDK + metadata carrier | `go.opentelemetry.io/otel` + `metadata.MD` text-map carrier |

---

## S1 · Concepts {#s1-concepts}

20 minutes. Read, and run the snippets that look surprising.

### Protobuf and buf

`proto/risk/v1/risk.proto` and `proto/acquirer/v1/acquirer.proto` declare the
wire contracts. Every RPC takes its own request message and returns its own
response message, even when the fields match today, so adding a field to
`CaptureRequest` later doesn't touch `RefundRequest`.

```protobuf
message AuthorizeRequest {
  string idempotency_key = 1;
  string payment_id = 2;
  string merchant_id = 3;
  int64 amount_minor = 4; // minor units: 1050 USD is $10.50
  string currency = 5;    // ISO 4217
  string source = 6;      // opaque card token
}
```

Money stays `int64 amount_minor` plus `string currency`, never `double`.
`buf.gen.yaml` generates the `.pb.go` and `_grpc.pb.go` files using code
generators pinned in `go.mod`'s `tool` block (Day 1):

```yaml title="buf.gen.yaml"
--8<-- "solutions/day09/buf.gen.yaml"
```

Every team member runs the exact same `protoc-gen-go` and
`protoc-gen-go-grpc` versions through `go tool`, without installing system
plugins.

### gRPC clients, servers and embedding

=== "C++"

    ```cpp
    class AcquirerImpl final : public acquirer::v1::AcquirerService::Service {
        grpc::Status Authorize(grpc::ServerContext* ctx,
                               const acquirer::v1::AuthorizeRequest* req,
                               acquirer::v1::AuthorizeResponse* res) override;
    };
    ```

=== "Go"

    ```go
    type AcquirerServer struct {
        acquirerv1.UnimplementedAcquirerServiceServer // new RPCs return Unimplemented
        Bank                                          *Acquirer
    }

    func (s *AcquirerServer) Authorize(ctx context.Context, r *acquirerv1.AuthorizeRequest) (*acquirerv1.AuthorizeResponse, error) {
        // ...
    }
    ```

`UnimplementedAcquirerServiceServer` implements every method on the service
interface returning `codes.Unimplemented`. Embedding it satisfies the
interface at compile time and keeps older servers compiling when you add a
new RPC to the `.proto` file. The generated getters (`r.GetAmountMinor()`)
handle nil receivers safely and return zero values.

On the client side, `grpc.NewClient(target, opts...)` builds a
`*grpc.ClientConn` without dialing yet: the first RPC opens the HTTP/2
connection, and a down target shows up as `codes.Unavailable` on that call.
One `*grpc.ClientConn` multiplexes concurrent RPCs over HTTP/2 and reconnects
in the background, so build it once at startup and share it.

### Deadlines and status codes

Every RPC takes a `context.Context`. When `ctx` has a deadline, grpc-go
encodes the remaining duration in the `grpc-timeout` header; on the server,
that remaining time becomes `ctx.Deadline()`, and client cancellation cancels
the server's `ctx` too. Never call an RPC with a deadline-free
`context.Background()` in production: a wedged downstream holds the caller's
goroutine until the process exits.

gRPC maps errors to a small set of status codes (`google.golang.org/grpc/codes`
and `status`):

| Code | What it means here | Safe to fail over? |
|---|---|---|
| `InvalidArgument`, `FailedPrecondition` | Caller bug or rejected input | No: retrying gets the same answer |
| `Unavailable` | Could not reach the service (simulator contract) | Yes for `Authorize`: nothing ran |
| `DeadlineExceeded`, `Canceled`, `Unknown`, `Internal` | Ambiguous: the call may have run | **No**: retry the **same** bank with the **same** key |

### Interceptors

A unary interceptor is gRPC's handler middleware:

```go
type UnaryClientInterceptor func(
    ctx context.Context, method string, req, reply any,
    cc *grpc.ClientConn, invoker grpc.UnaryInvoker, opts ...grpc.CallOption,
) error

type UnaryServerInterceptor func(
    ctx context.Context, req any,
    info *grpc.UnaryServerInfo, handler grpc.UnaryHandler,
) (any, error)
```

`obs.ClientInterceptor` ensures every outgoing RPC has a deadline (applying a
2s default if the caller forgot one), opens a client span, injects W3C
`traceparent` into outgoing gRPC `metadata.MD`, calls `invoker`, and records
the gRPC status code on the span. `obs.ServerInterceptor` extracts that trace
context from incoming metadata so client and server spans share one `TraceID`.

Unlike `net/http`, `grpc.NewServer()` does **not** recover panics in RPC
handlers by default. A panicking RPC crashes the whole server process unless
you add a recovery interceptor.

### Retries, backoff and full jitter

<div class="illo" data-illo="jitter"></div>

Retrying at once turns a blip into a stampede. Exponential backoff spaces the
retries out; full jitter randomizes them so clients stop arriving together.

??? info "What's happening"
    Retrying immediately on failure turns a blip into a thundering herd: every
    client retries at the same instant. Exponential backoff widens the wait as
    $base \cdot 2^{\text{attempt}}$ capped at `maxWait`, and **full jitter** picks
    a uniform random duration in $[0, \text{ceiling})$:

    ```go
    ceiling := maxWait
    if attempt < 62 && base<<attempt > 0 && base<<attempt < maxWait {
        ceiling = base << attempt
    }
    return time.Duration(rnd() * float64(ceiling))
    ```

    A retry budget matters too: `Router` caps retries at `MaxAttempts` (3 in
    `cmd/payd`) and stops at once when the caller's `ctx.Err()` is non-nil.

!!! example "Try it: full jitter and two %w verbs"
    Seeded so the sleeps are the same every run; change the seed to see
    the spread. Press **Run**, or **Edit** to change it first.

    ```go title="examples/tryit/day09-backoff/main.go"
    --8<-- "examples/tryit/day09-backoff/main.go"
    ```

### Circuit breakers

<div class="illo" data-illo="breaker"></div>

A circuit breaker stops calling a dependency that keeps failing, so calls
fail fast and the dependency gets room to recover, then lets one probe
through to see whether it has.

??? info "What's happening"
    Retries help transient glitches and hurt dead services. A circuit breaker
    stops calling a dependency that keeps failing so calls fail fast (or move to
    the backup bank) and the dependency gets breathing room to recover:

    ```mermaid
    stateDiagram-v2
      [*] --> Closed
      Closed --> Open: "failures >= threshold"
      Open --> HalfOpen: "after openFor (one winner)"
      HalfOpen --> Closed: "probe succeeds"
      HalfOpen --> Open: "probe fails (new openFor)"
    ```

    - **Closed.** Calls flow; `Success` resets `failures` to zero, `Failure`
      increments it. Reaching `threshold` moves to `Open`.
    - **Open.** `Allow` rejects immediately until `openFor` has elapsed.
    - **Half-open.** The first caller after the cooldown wins the CAS to
      `HalfOpen` and becomes the single probe (`probing` CAS). Other concurrent
      callers are rejected until that probe reports `Success` (back to `Closed`)
      or `Failure` (back to `Open` with a fresh cooldown).

### OpenTelemetry in Go

`go.opentelemetry.io/otel` splits the API (creating spans, propagating context)
from the SDK (`sdktrace.TracerProvider`, exporters). Libraries and
interceptors call `otel.Tracer(...)` and `otel.GetTextMapPropagator()`; only
`main` configures the provider with `obs.SetupTracing`, and flushes buffered
spans on shutdown via `tp.Shutdown`.

---

## S2 · Internals and gotchas {#s2-internals-and-gotchas}

20 minutes.

### Why Authorize is never hedged

On Day 6 you wrote `risk.Hedged`: send the check to replica A, wait 50ms,
and if A hasn't answered, send it to replica B too and take the first answer.
Risk checks have no side effects: a duplicate check wastes CPU, nothing else.

Hedging an `Authorize` call is a double charge waiting to happen. Bank `a1`
and bank `a2` do not share an idempotency store; sending `Authorize` to both
at once can approve and settle the card on both banks while your service
throws away the slower response. Even hedging two attempts to the **same**
bank with the same key doubles load on the bank for every slow request.

The asymmetry is the rule for today's drill:

- **Idempotent reads** (`RiskService.Check`): hedge across replicas, bound
  with a deadline, cancel losers via `ctx`.
- **Non-idempotent or side-effecting writes** (`AcquirerService.Authorize`,
  `Capture`, `Void`, `Refund`): never hedge. Only retry with the **same**
  `IdempotencyKey` to the **same** bank when the outcome is unknown.

### Error classification and two %w verbs

`acquirer.Client.classify` translates gRPC status codes into `payment`'s
domain errors while keeping the underlying gRPC status inspectable:

```go
case codes.Unavailable:
    return fmt.Errorf("%s %s: %w: %w", c.name, op, payment.ErrAcquirerUnavailable, err)
case codes.DeadlineExceeded, codes.Canceled, codes.Unknown, codes.Internal:
    return fmt.Errorf("%s %s: %w: %w", c.name, op, ErrOutcomeUnknown, err)
default: // InvalidArgument and friends: our bug, never retry
    return fmt.Errorf("%s %s: %w", c.name, op, err)
```

Go 1.20 allowed multiple `%w` verbs in one `fmt.Errorf` call (the returned
error implements `Unwrap() []error`). That lets `errors.Is(err, payment.ErrOutcomeUnknown)`
match the domain sentinel **and** `status.Code(err)` (which uses `errors.As`
internally) still extract `codes.DeadlineExceeded`.

Notice the deliberate assumption documented on `classify`: `sim.Acquirer`
only returns `codes.Unavailable` when it failed *before* charging, so `Router`
can safely fail over to `a2`. Against a real bank, a dropped TCP connection
mid-request is ambiguous and belongs in `ErrOutcomeUnknown`, never automatic
failover.

### Caller errors must not trip the breaker

If `payd` sends an `InvalidArgument` request (say, a missing idempotency key),
the bank answered cleanly and rejected bad input. Counting those against the
breaker would take a healthy bank out of rotation because of a client bug.

`Router.tryBank` treats the `default` branch (anything other than
`ErrAcquirerUnavailable` or `ErrOutcomeUnknown`) as a breaker `Success()` and
returns immediately without retrying. `Breaker.Do(fn, isFailure)` expresses the
same rule via its predicate.

### Monotonic clock and lock-free transitions

`breaker.Breaker` keeps no `sync.Mutex`. Every hot-path check (`Allow` in
`Closed` state) is one `atomic.Int32` load. Cooldown expiry stores
`openedAt` as nanoseconds since an `epoch := time.Now()` recorded in `New`:

```go
func (b *Breaker) now() int64 { return int64(time.Since(b.epoch)) }
```

`time.Since(b.epoch)` uses Go's monotonic clock reading, so an NTP step or
clock adjustment never cuts a cooldown short or stretches it to hours. Every
state edge uses `CompareAndSwap` so when 50 goroutines fail together, `onChange`
fires once (`closed->open`), and when the cooldown expires, only one goroutine
wins `open->half-open` (or `probing.CompareAndSwap(false, true)`) to run the
probe.

### Copying outgoing gRPC metadata

```go
md, _ := metadata.FromOutgoingContext(ctx)
md = md.Copy()
otel.GetTextMapPropagator().Inject(ctx, mdCarrier(md))
ctx = metadata.NewOutgoingContext(ctx, md)
```

`metadata.FromOutgoingContext` returns the internal map backing the context
value. Mutating it without `md.Copy()` is a data race whenever concurrent
goroutines derive requests from the same parent `ctx`. `NewOutgoingContext`
replaces the map on a child context instead.

### Testing gRPC without ports, and shutting servers down

`acquirer_test.go`, `risk/grpc_test.go` and `obs/grpc_test.go` use
`google.golang.org/grpc/test/bufconn`: an in-memory `net.Listener` paired with
`grpc.WithContextDialer`. Tests run the full HTTP/2 framing, protobuf
marshaling, interceptors, metadata and timeouts without binding ephemeral TCP
ports or flaking in parallel runs.

On the server side (`cmd/sim/main.go`), shutdown runs in three steps:

1. `hs.Shutdown()` flips the standard `grpc.health.v1` service to
   `NOT_SERVING`.
2. `srv.GracefulStop()` stops accepting new connections and waits for
   in-flight RPCs to finish.
3. A 5-second timer falls back to `srv.Stop()` so a wedged RPC can't hang
   shutdown forever.

---

## S3–S5 · Build {#s3-s5-build}

About 60 minutes: one session per step below.

### Start

```sh
cd ~/code/payd
"$COURSE/scripts/sync-tests.sh" 09 . proto buf.gen.yaml internal/sim cmd/sim cmd/payd
go get google.golang.org/grpc@v1.85.0 google.golang.org/protobuf@v1.36.12 \
  go.opentelemetry.io/otel@v1.47.0 \
  go.opentelemetry.io/otel/exporters/stdout/stdouttrace@v1.47.0 \
  go.opentelemetry.io/otel/sdk@v1.47.0 \
  go.opentelemetry.io/otel/trace@v1.47.0
go get -tool google.golang.org/protobuf/cmd/protoc-gen-go@v1.36.12 \
  google.golang.org/grpc/cmd/protoc-gen-go-grpc@v1.6.2
go run github.com/bufbuild/buf/cmd/buf@v1.75.0 generate
go test ./...   # internal/breaker, internal/acquirer, risk/grpc, obs/grpc and cmd/payd don't build yet
```

The extra paths are provided in full: `proto/` (`.proto` schemas and
`buf.yaml`), `buf.gen.yaml`, `internal/sim` (gains `SlowResponses` and gRPC
servers `AcquirerServer` and `RiskServer`), `cmd/sim` (standalone `risk` and
`acquirer` binaries with HTTP control endpoints) and `cmd/payd` (adds
`-risk-addrs`, `-acquirers` and `-trace`). `buf generate` writes `gen/`. If
Day 8 isn't finished, `"$COURSE/scripts/checkpoint.sh" 08 .` replaces your
code with the Day 8 solution. Commit first: it overwrites files.

### The API to implement

```go
// internal/breaker
var ErrOpen = errors.New("breaker: open")

type State int32

const (
    Closed State = iota
    Open
    HalfOpen
)

func (s State) String() string

type Breaker struct{ /* unexported fields */ }

func New(threshold int, openFor time.Duration, onChange func(from, to State)) *Breaker // panics if threshold < 1
func (b *Breaker) State() State
func (b *Breaker) Allow() bool
func (b *Breaker) Success()
func (b *Breaker) Failure()
func (b *Breaker) Do(fn func() error, isFailure func(error) bool) error

// internal/payment (additions)
var ErrOutcomeUnknown error

type AuthRequest struct {
    Acquirer       string // if set, pin to this bank
    IdempotencyKey string
    PaymentID      string
    MerchantID     string
    Amount         money.Amount
    Source         string
}

// internal/httpapi/problem.go (addition): map payment.ErrOutcomeUnknown to 504 "acquirer-timeout"

// internal/acquirer
var ErrOutcomeUnknown = fmt.Errorf("acquirer: %w", payment.ErrOutcomeUnknown)

type Client struct{ /* unexported fields */ }

func NewClient(name string, rpc acquirerv1.AcquirerServiceClient) *Client
func (c *Client) Authorize(ctx context.Context, r payment.AuthRequest) (payment.AuthResult, error)
func (c *Client) Capture(ctx context.Context, r payment.OpRequest) error
func (c *Client) Void(ctx context.Context, r payment.OpRequest) error
func (c *Client) Refund(ctx context.Context, r payment.OpRequest) error

type Bank struct {
    Name    string
    Client  payment.Acquirer
    Breaker *breaker.Breaker
}

type Router struct {
    Banks          []*Bank
    AttemptTimeout time.Duration
    MaxAttempts    int
    BaseBackoff    time.Duration
    MaxBackoff     time.Duration
}

func (r *Router) Authorize(ctx context.Context, req payment.AuthRequest) (payment.AuthResult, error)
func (r *Router) Capture(ctx context.Context, req payment.OpRequest) error
func (r *Router) Void(ctx context.Context, req payment.OpRequest) error
func (r *Router) Refund(ctx context.Context, req payment.OpRequest) error
func Backoff(attempt int, base, maxWait time.Duration, rnd func() float64) time.Duration

// internal/risk
func GRPC(name string, client riskv1.RiskServiceClient) Checker

// internal/obs
func SetupTracing(w io.Writer, service string) (func(context.Context) error, error)
func ClientInterceptor(log *slog.Logger, defaultTimeout time.Duration) grpc.UnaryClientInterceptor
func ServerInterceptor(log *slog.Logger) grpc.UnaryServerInterceptor
```

Rules the tests check:

- **`breaker`.** Opens after `threshold` consecutive failures; `Success`
  resets the streak. Under `synctest`: rejects during `openFor`, lets one
  probe through (`half-open`) after `openFor`, re-opens on probe failure with
  a fresh cooldown, and closes on probe success. `onChange` fires on each
  edge. `Do` ignores non-failures per `isFailure` and returns `ErrOpen`
  without calling `fn` when open. Fifty concurrent failures open once; 50
  concurrent `Allow` calls after cooldown allow one probe.
- **`acquirer`.** Healthy `a1` handles `Authorize` once without touching `a2`.
  When `a1` fails with `Unavailable`, `Router` fails over to `a2` and opens
  `a1`'s breaker after 3 failures so payments 4 and 5 skip `a1`. All banks
  down returns `ErrAcquirerUnavailable`. When `a1` answers too slowly after
  charging (`SlowResponses(1, time.Second)` > 200ms attempt timeout),
  `Router` retries `a1` with the same key (`a1` gets 2 calls and 1 charge;
  `a2` is untouched). Exhausting retries returns `ErrOutcomeUnknown`, not
  `ErrAcquirerUnavailable`. Pinned `Acquirer` targets only that bank (unknown
  bank returns an error). `Capture` goes only to the authorizing bank.
  `InvalidArgument` returns an error without opening the breaker. `Backoff`
  returns `[0, min(maxWait, base*2^attempt))` and handles huge `attempt`
  values without overflow.
- **`risk.GRPC`.** `tok_risky` scores 95; `risk.Hedged` across a 2s replica
  and a 5ms replica finishes shortly after the 50ms hedge delay.
- **`obs`.** `ClientInterceptor` sets `defaultTimeout` when the caller has no
  deadline, injects W3C `traceparent` metadata, and `ServerInterceptor`
  extracts it so client and server spans share one valid `TraceID`.

### S3 · Circuit breaker and error vocabulary {#s3-circuit-breaker-and-error-vocabulary}

Write `internal/breaker/breaker.go` (`State`, `ErrOpen`, `Breaker` with
atomics and monotonic `epoch`). In `internal/payment/service.go`, add
`ErrOutcomeUnknown` and `AuthRequest.Acquirer`. In `internal/httpapi/problem.go`,
map `payment.ErrOutcomeUnknown` to `504` (`http.StatusGatewayTimeout`, slug
`"acquirer-timeout"`).

```sh
go test -race ./internal/breaker ./internal/payment ./internal/httpapi
```

### S4 · Acquirer client and router {#s4-acquirer-client-and-router}

Write `internal/acquirer/client.go` (wrapping `acquirerv1.AcquirerServiceClient`
and `classify`) and `internal/acquirer/router.go` (`Router`, `tryBank`,
`attempt`, `Backoff` and context-aware `sleep`).

```sh
go test -race ./internal/acquirer
```

### S5 · gRPC risk checker, tracing and simulators {#s5-grpc-risk-checker-tracing-and-simulators}

Write `internal/risk/grpc.go` (`GRPC`) and `internal/obs/grpc.go`
(`SetupTracing`, `mdCarrier`, `ClientInterceptor`, `ServerInterceptor`). Then
run the full test suite and linter:

```sh
go test -race ./...
go mod tidy
golangci-lint run
```

Now run the five-process smoke test across terminals (or backgrounded jobs):

```sh
go run ./cmd/sim risk -addr 127.0.0.1:7101 &
go run ./cmd/sim risk -addr 127.0.0.1:7102 &
go run ./cmd/sim acquirer -name a1 -addr 127.0.0.1:7201 -control 127.0.0.1:7291 &
go run ./cmd/sim acquirer -name a2 -addr 127.0.0.1:7202 -control 127.0.0.1:7292 &
go run ./cmd/payd -risk-addrs 127.0.0.1:7101,127.0.0.1:7102 \
  -acquirers a1=127.0.0.1:7201,a2=127.0.0.1:7202 -trace
```

In another terminal, send one payment, break `a1`, and send six more:

```sh
KEY='Authorization: Bearer payd_sk_test_dev_m42'
curl -s -H "$KEY" -d '{"amount":10000,"currency":"JPY","source":"tok_ok"}' localhost:8080/v1/payments
curl -s -X POST 127.0.0.1:7291/failure-rate -d 1
for i in 1 2 3 4 5 6; do
  curl -s -H "$KEY" -d '{"amount":10000,"currency":"JPY","source":"tok_ok"}' localhost:8080/v1/payments
  echo
done
curl -s 127.0.0.1:7291/stats
curl -s 127.0.0.1:7292/stats
```

The first payment clears on `a1`. Once `a1`'s failure rate is 1, payments
fail over to `a2`, `payd` logs `a1`'s breaker opening on the fifth failure,
and the sixth payment skips `a1` completely (`a1` stops at 7 calls and 1
charge; `a2` serves all 6 failover payments):

```text
{"time":"2026-11-29T14:39:59.084090338+05:30","level":"WARN","msg":"acquirer breaker","bank":"a1","from":"closed","to":"open"}
```

```json
{"calls":7,"charges":1}
{"calls":12,"charges":6}
```

Wait 10 seconds (`openFor`), reset `a1` with
`curl -X POST 127.0.0.1:7291/failure-rate -d 0`, and send another payment:
one half-open probe succeeds and `payd` logs `half-open` → `closed`. Stop
the background jobs when done.

**Stretch.** Add a `prometheus.GaugeVec` for breaker state per bank on
`obs.Metrics` and update it from `onChange`. Or add mTLS between `payd` and
`cmd/sim` using an ephemeral test CA (`crypto/x509` + `credentials.NewTLS`)
so no plaintext credentials stay on the wire.

??? example "Today's tests"

    === "breaker_test.go"

        ```go
        --8<-- "solutions/day09/internal/breaker/breaker_test.go"
        ```

    === "router_test.go"

        ```go
        --8<-- "solutions/day09/internal/acquirer/router_test.go"
        ```

    === "risk/grpc_test.go"

        ```go
        --8<-- "solutions/day09/internal/risk/grpc_test.go"
        ```

    === "obs/grpc_test.go"

        ```go
        --8<-- "solutions/day09/internal/obs/grpc_test.go"
        ```

??? tip "Hint 1: the atomic circuit breaker"
    Keep `epoch := time.Now()` so `b.now()` is `int64(time.Since(b.epoch))`.
    In `Allow`, `Open` checks `b.now()-b.openedAt.Load() < int64(b.openFor)`
    and races `b.transition(Open, HalfOpen)` plus `b.probing.Store(true)`;
    losers call `tryProbe()` (`state == HalfOpen && probing.CompareAndSwap(false, true)`).
    In `Failure`, try `transition(HalfOpen, Open)` first (failed probe resets
    `openedAt` and clears `probing`), then `failures.Add(1) >= threshold && transition(Closed, Open)`.

??? tip "Hint 2: client error classification"
    In `acquirer.Client.classify`, switch on `status.Code(err)`: `Unavailable`
    wraps `payment.ErrAcquirerUnavailable` and `err`; `DeadlineExceeded`,
    `Canceled`, `Unknown` and `Internal` wrap `ErrOutcomeUnknown` and `err`;
    everything else wraps only `err`. Two `%w` verbs let `errors.Is` match our
    sentinel while `status.Code` still finds the gRPC status underneath.

??? tip "Hint 3: router failover vs same-bank retry"
    In `route`, if `pinned` is set, filter `r.Banks` to that bank alone. Loop
    over `banks` calling `tryBank`: nil returns nil; `errors.Is(err, payment.ErrAcquirerUnavailable)`
    continues to the next bank; anything else (`ErrOutcomeUnknown` or a
    caller error) returns immediately. Inside `tryBank`, only `ErrOutcomeUnknown`
    continues the retry loop (with `Backoff` and `ctx.Err()` check); caller
    errors call `b.Breaker.Success()` and return at once.

??? tip "Hint 4: metadata carrier and deadline injection"
    `type mdCarrier metadata.MD` implements `Get`, `Set` and `Keys` for
    OpenTelemetry's `TextMapCarrier`. In `ClientInterceptor`, apply
    `context.WithTimeout(ctx, defaultTimeout)` when `_, ok := ctx.Deadline(); !ok`,
    start the client span, copy `metadata.FromOutgoingContext(ctx)` with
    `md.Copy()` before calling `Inject`, and attach it with
    `metadata.NewOutgoingContext`.

??? success "Reference solution"

    === "breaker.go"

        ```go
        --8<-- "solutions/day09/internal/breaker/breaker.go"
        ```

    === "client.go"

        ```go
        --8<-- "solutions/day09/internal/acquirer/client.go"
        ```

    === "router.go"

        ```go
        --8<-- "solutions/day09/internal/acquirer/router.go"
        ```

    === "risk/grpc.go"

        ```go
        --8<-- "solutions/day09/internal/risk/grpc.go"
        ```

    === "obs/grpc.go"

        ```go
        --8<-- "solutions/day09/internal/obs/grpc.go"
        ```

    === "problem.go"

        ```go
        --8<-- "solutions/day09/internal/httpapi/problem.go"
        ```

Commit when it's green:

```sh
git add -A && git commit -m "Day 9: gRPC risk and acquirer services, breakers, retries, OTel"
```

---

## S6 · Drill {#s6-drill}

20 minutes. Set the timer, answer out loud as if to an interviewer (aim
for 3–4 minutes), then open the model answer and compare.

> Your service calls two external dependencies: a fraud risk scorer and a
> payment acquirer that authorizes cards. Why is it safe to hedge the risk
> call across replicas, and why must you never hedge (or blindly fail over)
> the card authorization?

??? note "Model answer"
    **What's being tested.** Whether you distinguish read-only idempotent
    calls from state-mutating calls that move money, and how that distinction
    governs hedging, retries, failover and timeouts.

    **Senior-level outline.**

    1. **Risk checks are read-only.** Calling two replicas with the same
       payload computes the same score twice and changes nothing. After a
       short hedge delay (around p95, say 50ms), sending a second request
       cuts tail latency; the first response wins and `context` cancellation
       aborts the loser. The only cost is extra CPU on the risk tier.
    2. **Authorizations mutate external state.** Two acquirers don't share an
       idempotency table, so hedging across `a1` and `a2` can charge the card
       twice. Even hedging two requests to the same bank wastes bank capacity
       and risks partial failure if the key wasn't already recorded.
    3. **Split failures into "never ran" vs "unknown outcome".** Only an error
       known to occur before leaving the client (connection refused, an open
       circuit breaker, or our simulator's `Unavailable` contract) is safe to
       fail over to `a2`.
    4. **Timeout = unknown outcome.** A `DeadlineExceeded` or mid-flight drop
       means `a1` may already have charged the card. Retry the **same** bank
       (`a1`) with the **same** `Idempotency-Key` using exponential backoff
       with full jitter, never `a2`. If retries exhaust, return `504` (`ErrOutcomeUnknown`)
       and pin `a1` when the client retries (Day 11).
    5. **Circuit breakers protect both sides.** A per-bank atomic breaker
       stops sending fresh traffic to a failing bank (`closed->open->half-open`),
       and caller errors (`InvalidArgument`) don't trip it.
    6. **Deadlines end to end.** A client interceptor guarantees every RPC
       carries a deadline (`grpc-timeout`), so retries and slow banks never
       exceed the caller's budget.

    **Follow-ups to expect.**

    - *"What if a retry storm hits a recovering bank?"* Exponential backoff
      with full jitter spreads retries out, the breaker limits traffic to
      one half-open probe per cooldown, and bounded `MaxAttempts` caps total
      amplification.
    - *"What if the client retries after your `504`?"* Store the chosen
      acquirer with the idempotency record before or on unknown outcome and
      pass `AuthRequest.Acquirer` on replay (Day 11) so the retry goes back
      to `a1`, not `a2`.
    - *"When does hedging hurt the risk service?"* When the tier is already
      overloaded. A small hedge delay near p95 keeps extra load low, and you
      disable hedging or trip a breaker if error rates climb.
    - *"Does `bufconn` test real serialization and deadlines?"* Yes: it uses
      the full gRPC HTTP/2 transport, protobuf codecs, interceptors and
      `grpc-timeout` propagation, just over an in-memory pipe instead of TCP.

    **C++ comparison worth saying.** In C++ you'd use `grpc::ClientContext`
    deadlines and explicit channel management; in Go the deadline and trace
    context travel inside `context.Context` across `errgroup`, interceptors
    and RPCs uniformly, and lock-free `sync/atomic` CAS transitions keep the
    breaker simple without worrying about `memory_order` tuning.

    **Where it comes up.** This is the core of the 5-minute scatter-gather
    [walkthrough](../interview/walkthrough.md) on the [interview checklist](../interview/index.md),
    and the primary resilience story for fintech and platform teams such as
    Money Forward, OneBullEx, Cybozu and LegalOn in
    [target companies](../interview/companies.md).

---

## Wrap-up

**Interview checklist items covered today:** the 5-minute scatter-gather
walkthrough (bounded fan-out, hedging only on idempotent reads, circuit
breaker on atomics, keyed retries with jitter) and OpenTelemetry trace
propagation across services. See the
[interview checklist](../interview/index.md).

**Further reading** (all free and official):

- [Protocol Buffers documentation](https://protobuf.dev/) and
  [Buf documentation](https://buf.build/docs/)
- [gRPC Go docs](https://grpc.io/docs/languages/go/), and the gRPC guides on
  [deadlines](https://grpc.io/docs/guides/deadlines/),
  [status codes](https://grpc.io/docs/guides/status-codes/) and
  [health checking](https://grpc.io/docs/guides/health-checking/)
- [`google.golang.org/grpc` package docs](https://pkg.go.dev/google.golang.org/grpc)
- [OpenTelemetry for Go](https://opentelemetry.io/docs/languages/go/)
- [AWS Builders' Library: Timeouts, retries, and backoff with jitter](https://aws.amazon.com/builders-library/timeouts-retries-and-backoff-with-jitter/)

**New rows for the [C++ → Go reference](../reference/index.md):**
`protoc` + `grpc::Service` → `buf` + `go tool protoc-gen-go` / `protoc-gen-go-grpc`
with embedded `Unimplemented*Server`; `grpc::Channel` → `*grpc.ClientConn` from
`grpc.NewClient`; `ClientContext::set_deadline` → `context.WithTimeout` (sent
as `grpc-timeout`); gRPC interceptors → `UnaryClientInterceptor` /
`UnaryServerInterceptor`.
