# Take-home playbook

Several companies on your list test with code before they talk design. Mujin
lists a take-home coding test, HENNGE an online coding challenge, and
Recursive a pair-programming interview. The [target companies](companies.md)
page has the sources. The formats differ, but reviewers look for the same
things. They want a working solution, clear decisions, tests that prove it,
and no surprises when they run it.

`payd` is your model throughout. A take-home is a one-day `payd`: a small
service or library, built test-first, with honest trade-offs in the README.

## Before you write code

Read the prompt twice
:   Underline every requirement and every number (limits, sizes, latency).
    List the inputs, outputs and error cases you can see. Anything the
    prompt leaves open is a decision you'll write down.

Ask, then assume : If there's a channel for questions, ask the one or two
that change the design. For example: "Can the same request arrive twice?" or
"Is persistence required, or is in-memory fine?" Everything else becomes an
explicit assumption in the README, so the reviewer sees a decision, not an
oversight.

Time-box it
:   If they say "about 4 hours", spend about 4 hours. Reviewers compare
    submissions at the stated budget, and a 20-hour submission reads as
    poor scoping, not dedication. A plan that works for a 4-hour budget:

    | Block | Time | Output |
    |---|---|---|
    | Read, ask, design | 30 min | Assumptions list, package sketch, API shape |
    | Core logic, test-first | 2 h | The domain package green under `-race` |
    | Wiring | 45 min | `cmd/` binary, config, logging, shutdown |
    | Polish | 30 min | Lint clean, README, a last read-through of the diff |
    | Buffer | 15 min | Something always takes longer |

!!! warning "C++ instinct"
    The C++ habit is to build the abstraction layer first. In a Go
    take-home, start with the concrete type. Add one interface at the seam
    that you actually need to fake in tests: a clock, a store, an upstream
    client. Interfaces in Go are defined by the consumer, after the fact.
    Day [7](../course/day-07.md) covers why.

## Repo layout

Small and conventional. Reviewers should find `main` and the core logic in
seconds.

```text
take-home/
├── go.mod                 go 1.26.0 + toolchain go1.26.11
├── go.sum
├── Makefile               test, lint, run, build
├── README.md              read first by every reviewer
├── .golangci.yml          copied from the course repo
├── Containerfile          optional, small
├── cmd/
│   └── server/
│       └── main.go        flags, env, wiring, shutdown. No logic.
└── internal/
    ├── ratelimit/         the core: pure Go, no I/O, heavily tested
    │   ├── bucket.go
    │   └── bucket_test.go
    └── httpapi/           thin HTTP layer over the core
        ├── handler.go
        └── handler_test.go
```

- One `go.mod`, pinned exactly like [Setup](../setup.md) describes, so the
  reviewer's newer Go can't change the result.
- `internal/` for everything that isn't `main`. It tells the reviewer there's
  no public API to judge.
- No `pkg/`, no `utils/`, no `models/`. Packages are named for what they
  provide.

A Makefile so nobody has to guess the commands:

```make title="Makefile"
export GOTOOLCHAIN := go1.26.11

.PHONY: test lint run build
test:
	go test -race -count=1 ./...
lint:
	golangci-lint run
run:
	go run ./cmd/server
build:
	CGO_ENABLED=0 go build -trimpath -o bin/server ./cmd/server
```

## What reviewers read first

In roughly this order, so polish in roughly this order:

1. **README.** Can they run it in one command? Do they understand your
   decisions and what you left out?
2. **Tests.** Do they exist, do they pass with `-race`, and do they test
   behavior rather than implementation? Table-driven tests show the cases
   you thought about at a glance.
3. **Error handling.** Every error checked, wrapped with context, and turned
   into the right status at the edge. Day [1](../course/day-01.md)'s drill
   is the model.
4. **`main` and wiring.** Config, logging, timeouts, shutdown. This is
   where senior and mid-level submissions differ most.
5. **Concurrency.** Shared state behind a mutex or owned by one goroutine,
   every goroutine with a way to stop, `context` passed through.

## The code that signals seniority

### Table-driven tests

```go title="internal/ratelimit/bucket_test.go"
func TestBucketAllow(t *testing.T) {
	tests := []struct {
		name  string
		burst int
		calls int
		want  int // allowed calls
	}{
		{"under burst", 5, 3, 3},
		{"exactly burst", 5, 5, 5},
		{"over burst", 5, 8, 5},
		{"zero burst rejects all", 0, 3, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clock := newFakeClock()
			b := ratelimit.New(tt.burst, time.Second, clock.Now)
			got := 0
			for range tt.calls {
				if b.Allow() {
					got++
				}
			}
			if got != tt.want {
				t.Errorf("allowed %d of %d calls, want %d", got, tt.calls, tt.want)
			}
		})
	}
}
```

Since Go 1.22 each iteration has its own `tt`, so the old `tt := tt` line is
gone. Inject the clock (here a `func() time.Time`) instead of sleeping in
tests. For code with goroutines and timers, `testing/synctest` does the same
job without the injection (Day [16](../course/day-16.md)).

Run everything with the race detector, always:

```sh
go test -race -count=1 ./...
golangci-lint run
```

Add one concurrency test that hammers shared state from many goroutines,
even if the prompt doesn't ask. `-race` only finds races that actually
happen during the run.

### Configuration from flags and environment

```go title="cmd/server/main.go (excerpt)"
func envOr(key, def string) string {
	if v, ok := os.LookupEnv(key); ok {
		return v
	}
	return def
}

addr := flag.String("addr", envOr("ADDR", ":8080"), "listen address")
flag.Parse()
```

The standard `flag` package is enough. Check config at startup and exit
non-zero with a clear message. Don't discover a bad value on the first
request.

### Logging with slog

```go
logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
slog.SetDefault(logger)
slog.Info("listening", "addr", *addr)
```

Structured key-value pairs, one log line per request at most, and errors
logged once at the edge, not at every layer. Day [22](../course/day-22.md).

### Timeouts and graceful shutdown

Thirty lines, and the most visible senior signal in `main.go`:

```go title="cmd/server/main.go (excerpt)"
func run(addr string, h http.Handler) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	srv := &http.Server{
		Addr:              addr,
		Handler:           h,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	errc := make(chan error, 1) // buffered: the goroutine never blocks, even if nobody reads
	go func() { errc <- srv.ListenAndServe() }()

	select {
	case err := <-errc:
		return err // failed to start, e.g. port in use
	case <-ctx.Done():
	}
	stop() // a second Ctrl-C now kills the process immediately

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return srv.Shutdown(shutdownCtx) // stop accepting, wait for in-flight requests
}
```

`ListenAndServe` returns `http.ErrServerClosed` as soon as `Shutdown` starts,
so `main` must wait for `Shutdown` itself to return. Day
[38](../course/day-38.md) adds readiness flips and worker draining.

### A small Containerfile

Only if the prompt mentions deployment, or it costs you five minutes:

```dockerfile title="Containerfile"
FROM docker.io/library/golang:1.26.11 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -o /out/server ./cmd/server

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/server /server
ENTRYPOINT ["/server"]
```

Build with `podman build -t take-home .`. Day [41](../course/day-41.md) has
the full version with `GOMEMLIMIT` and probes.

## Don't over-engineer

| Skip | Do instead |
|---|---|
| Splitting into microservices | One binary with clean packages |
| Kafka, Redis, a real database "for realism" | An in-memory store behind an interface, and a README line on what you'd use in production |
| A DI framework, an ORM, a generic repository layer | Constructors that take their dependencies, plain SQL if you need SQL |
| Interfaces for every type | Interfaces at the seams your tests fake |
| Custom logging or config libraries | `log/slog`, `flag`, `os.LookupEnv` |
| A 100% coverage chase | Tests for every requirement and every error path you named |

The README's "what I'd do next" section is where production ambition
belongs. It shows you know, without spending the time budget on it.

## README template

```markdown title="README.md"
# <Project name>

<One paragraph: what this does and for whom.>

## Run it

    make test     # go test -race ./...
    make run      # listens on :8080 (ADDR to change)

    curl -s localhost:8080/v1/... | jq

Requires Go 1.26 (the toolchain is pinned in go.mod).

## Assumptions

- <Each open question from the prompt, and the answer you chose.>

## Design

<5–10 lines. The packages and what each owns. How a request flows.
Where state lives and how it's protected (mutex, single owner goroutine).>

## Trade-offs

- <Choice> because <reason>; the cost is <cost>.
- In-memory store: simple and fast to test; data is lost on restart.

## Testing

<What's covered: table-driven unit tests, a concurrency test under -race,
an HTTP test with httptest. What isn't, and why.>

## What I'd do next

- <Persistence, metrics, auth, load testing: in priority order, one line each.>
```

## Pre-submission checklist

- [ ] `make test` passes on a clean clone (`git clone` into `/tmp` and run
  it. This catches missing files).
- [ ] `go test -race ./...` and `golangci-lint run` are clean.
- [ ] `go.mod` has `go 1.26.0` and `toolchain go1.26.11`, and `go mod tidy`
  changes nothing.
- [ ] Every error is checked. No `panic` on bad input. No `log.Fatal`
  outside `main`.
- [ ] Every goroutine has a way to stop. `context` flows from the request.
- [ ] The HTTP server has timeouts and shuts down on `SIGTERM`.
- [ ] No secrets, binaries, `.DS_Store` or editor files committed.
- [ ] The README covers run, assumptions, design, trade-offs and next steps.
- [ ] Commit history is small, logical steps with clear messages, not one
  "final" commit.
- [ ] You re-read the prompt one last time and every requirement maps to
  code and a test.

## Live coding and pair programming {#pair-programming}

Recursive's process includes a pair-programming interview, and live coding
rounds elsewhere work the same way. The interviewer is grading how you work
as much as what you produce.

- **Think aloud.** Say what you're about to do and why, before you type.
  Silence for five minutes reads as being stuck, even when you aren't.
- **Restate the problem and check one example** before writing code.
- **Tests first, or at least early.** Write the first table-driven case,
  watch it fail, make it pass. It shows the interviewer your target and
  catches misunderstandings in minute five, not minute forty.
- **Smallest working version first**, then iterate: a mutex around a map
  before a sharded cache, a single goroutine before a pool.
- **Small commits** (or clear checkpoints if there's no git): each one a
  green state you can return to.
- **Run `-race` out loud** when there's concurrency: "Let me prove this is
  race-free." It's the cheapest senior signal there is.
- **Take hints gracefully.** If the interviewer nudges, follow it and say
  what you learned. Arguing a hint costs more than the hint.
- **Narrate trade-offs as you go**: "I'll use a mutex here. With heavy read
  contention I'd look at sharding, which I can show if we have time."
- **Know your editor.** Running a single test, jumping to a definition and
  renaming a symbol should be muscle memory before the interview day.

## How `payd` maps to a take-home

| Take-home expectation | Where `payd` shows it |
|---|---|
| Domain logic separated from transport | `internal/money`, `internal/ledger`, `internal/payment` vs `internal/httpapi` ([capstone](../capstone/index.md)) |
| Typed errors mapped to status codes at the edge | Days [1](../course/day-01.md) and [22](../course/day-22.md), problem details in the [API](../capstone/api.md) |
| Tests the reviewer can trust | Every day's synced tests, `go test -race ./...` |
| Bounded input and server timeouts | Day [22](../course/day-22.md), [security notes](../capstone/security.md) |
| Idempotent writes | Day [32](../course/day-32.md) |
| Graceful shutdown | Day [38](../course/day-38.md) |
| A container image | Day [41](../course/day-41.md) |
