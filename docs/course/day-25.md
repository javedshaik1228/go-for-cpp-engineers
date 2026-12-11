# Day 25 · gRPC and circuit breakers

Until today `payd`'s bank and risk checks lived in the same process. Today they move into separate services over gRPC:

1. You define the contracts in Protobuf, and generate the Go bindings with `buf`.
2. You add OpenTelemetry tracing and default deadlines to unary interceptors.
3. You put each bank behind an atomic circuit breaker, and a router. The
   router knows when retrying is safe, and when failing over would charge a
   customer twice.

| | Session | What you do |
|---|---|---|
| S1 | [Learn](#s1-learn) | Protobuf and buf. gRPC clients, servers and embedding. Deadlines and status codes. Circuit breakers. … |
| S2 | [Build](#s2-build) | Circuit breaker and error vocabulary |
| S3 | [Finish and explain](#s3-finish-and-explain) | Get today's tests green, then answer one question out loud |

**By the end of today** the circuit breaker and the error vocabulary are green, and you can draw a breaker's three states.

| C++ you know | Go you'll use today |
|---|---|
| `protoc` in CMake, `grpc::Service` | `buf` plus `go tool protoc-gen-go` and `protoc-gen-go-grpc` |
| Override pure virtual RPCs. Adding an RPC breaks subclasses | Embed `Unimplemented*Server`: new RPCs return `Unimplemented` |
| `grpc::ClientContext::set_deadline` | `context.WithTimeout` passed into the RPC (sent as `grpc-timeout`) |
| `grpc::experimental::Interceptor` | `grpc.UnaryClientInterceptor` and `grpc.UnaryServerInterceptor` |
| `grpc::Channel` | `*grpc.ClientConn` from `grpc.NewClient` (lazy, multiplexed HTTP/2) |
| `std::atomic` state machine with `compare_exchange_weak` | `atomic.Int32`, `atomic.Int64`, `atomic.Bool` with `CompareAndSwap` |
| OpenTelemetry C++ SDK + metadata carrier | `go.opentelemetry.io/otel` + `metadata.MD` text-map carrier |

---

## S1 · Learn {#s1-learn}

20 minutes. Read, and run the snippets that look surprising.

### Protobuf and buf

`proto/risk/v1/risk.proto` and `proto/acquirer/v1/acquirer.proto` declare
the wire contracts. Every RPC takes its own request message and returns its
own response message, even when the fields match today. So adding a field to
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
--8<-- "solutions/day27/buf.gen.yaml"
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
`*grpc.ClientConn` without dialing yet. The first RPC opens the HTTP/2
connection, and a down target shows as `codes.Unavailable` on that call. One
`*grpc.ClientConn` multiplexes concurrent RPCs over HTTP/2 and reconnects in
the background, so build it once at startup and share it.

### Deadlines and status codes

Every RPC takes a `context.Context`. When `ctx` has a deadline, grpc-go
encodes the remaining duration in the `grpc-timeout` header. On the server,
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

### Circuit breakers

<div class="illo" data-illo="breaker"></div>

A circuit breaker stops calling a dependency that keeps failing, so calls
fail fast and the dependency gets room to recover. Then it lets one probe
through to see whether it has.

??? info "What's happening"
    Retries help transient glitches and hurt dead services. A circuit
    breaker stops calling a dependency that keeps failing. Calls fail fast
    (or move to the backup bank), and the dependency gets time to recover:

    ```mermaid
    stateDiagram-v2
      [*] --> Closed
      Closed --> Open: "failures >= threshold"
      Open --> HalfOpen: "after openFor (one winner)"
      HalfOpen --> Closed: "probe succeeds"
      HalfOpen --> Open: "probe fails (new openFor)"
    ```

    - **Closed.** Calls flow. `Success` resets `failures` to zero, `Failure`
      increments it. Reaching `threshold` moves to `Open`.
    - **Open.** `Allow` rejects immediately until `openFor` has elapsed.
    - **Half-open.** The first caller after the cooldown wins the CAS to
      `HalfOpen` and becomes the single probe (`probing` CAS). Other concurrent
      callers are rejected until that probe reports `Success` (back to `Closed`)
      or `Failure` (back to `Open` with a fresh cooldown).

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
state edge uses `CompareAndSwap`. So when 50 goroutines fail together,
`onChange` fires once (`closed->open`). And when the cooldown expires, only
one goroutine wins `open->half-open` (or `probing.CompareAndSwap(false,
true)`) to run the probe.

---

## S2 · Build {#s2-build}

20 minutes.

### Start

```sh
cd ~/code/payd
course sync 25 . proto buf.gen.yaml internal/sim cmd/sim cmd/payd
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
Day 24 isn't finished, `course checkpoint 24 .` replaces your
code with the Day 24 solution. Commit first: it overwrites files.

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

- **`breaker`.** Opens after `threshold` consecutive failures. `Success`
  resets the streak. Under `synctest`: rejects during `openFor`, lets one
  probe through (`half-open`) after `openFor`, re-opens on probe failure with
  a fresh cooldown, and closes on probe success. `onChange` fires on each
  edge. `Do` ignores non-failures per `isFailure` and returns `ErrOpen`
  without calling `fn` when open. Fifty concurrent failures open once. 50
  concurrent `Allow` calls after cooldown allow one probe.
- **`acquirer`.** Healthy `a1` handles `Authorize` once without touching `a2`.
  When `a1` fails with `Unavailable`, `Router` fails over to `a2` and opens
  `a1`'s breaker after 3 failures so payments 4 and 5 skip `a1`. All banks
  down returns `ErrAcquirerUnavailable`. When `a1` answers too slowly after
  charging (`SlowResponses(1, time.Second)` > 200ms attempt timeout),
  `Router` retries `a1` with the same key (`a1` gets 2 calls and 1 charge.
  `a2` is untouched). Exhausting retries returns `ErrOutcomeUnknown`, not
  `ErrAcquirerUnavailable`. Pinned `Acquirer` targets only that bank (unknown
  bank returns an error). `Capture` goes only to the authorizing bank.
  `InvalidArgument` returns an error without opening the breaker. `Backoff`
  returns `[0, min(maxWait, base*2^attempt))` and handles huge `attempt`
  values without overflow.
- **`risk.GRPC`.** `tok_risky` scores 95. `risk.Hedged` across a 2s replica
  and a 5ms replica finishes shortly after the 50ms hedge delay.
- **`obs`.** `ClientInterceptor` sets `defaultTimeout` when the caller has no
  deadline, injects W3C `traceparent` metadata, and `ServerInterceptor`
  extracts it so client and server spans share one valid `TraceID`.

### Circuit breaker and error vocabulary {#s3-circuit-breaker-and-error-vocabulary}

Write `internal/breaker/breaker.go` (`State`, `ErrOpen`, `Breaker` with
atomics and monotonic `epoch`). In `internal/payment/service.go`, add
`ErrOutcomeUnknown` and `AuthRequest.Acquirer`. In `internal/httpapi/problem.go`,
map `payment.ErrOutcomeUnknown` to `504` (`http.StatusGatewayTimeout`, slug
`"acquirer-timeout"`).

```sh
go test -race ./internal/breaker ./internal/payment ./internal/httpapi
```

---

## S3 · Finish and explain {#s3-finish-and-explain}

20 minutes.

Finish today's build step until its tests pass. Then answer the question out loud, as you would to a colleague or an interviewer. Take three or four minutes, then open the model answer to compare.

> How does a circuit breaker work, and which errors should count against it?

??? note "Model answer"
    1. **Three states.** Closed passes calls and counts failures. Past a threshold it opens and fails fast. After a cool-down it goes half-open and lets a few trial calls through.
    2. **Only the dependency's failures count:** timeouts, unavailable, 5xx. A caller's own error, such as a validation failure, must not trip it.
    3. **Why:** failing fast protects the caller's threads and gives the struggling dependency room to recover.
    4. **Implementation:** state transitions with atomics or a small mutex, time from the monotonic clock, and metrics on every transition.

## Wrap-up

Next: [Day 26 · Retries and interceptors](day-26.md), which carries on from here.
