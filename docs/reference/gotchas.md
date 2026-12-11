# Gotchas for C++ engineers

Thirty-two traps that compile cleanly and then misbehave, grouped by area.
Each has the one-line version, a snippet where it helps, and the day that
takes it apart. The day pages flag the same traps in
`C++ instinct` boxes as they come up.

!!! tip "Let the tools catch the cheap ones"
    `go vet` catches copied locks, lost `cancel` functions, printf
    mismatches, `string(int)` conversions and (since Go 1.25) a misplaced
    `WaitGroup.Add`. `go test` runs a few vet checks automatically.
    Run `go vet ./...` or golangci-lint for the rest. Everything else on
    this page needs you.

## Values and types

### No implicit numeric conversions

Not even widening. Untyped constants are the only values that adapt.

```go
var n int32 = 5
var total int64 = 10
total += n         // compile error: mismatched types int64 and int32
total += int64(n)  // fine

d := 3
time.Sleep(d * time.Second)                // compile error: int * time.Duration
time.Sleep(time.Duration(d) * time.Second) // fine
```

[Day 1](../course/day-01.md)

### Integer overflow wraps, division has its own rules

Signed overflow is defined and wraps silently. `MinInt64 / -1` is `MinInt64`
rather than a trap, and run-time division by zero panics. Shifts by at least
the width are defined: they produce 0, or -1 for a negative signed value
shifted right.

```go
x := int8(127)
x++ // -128, no panic, no UB
```

[Day 1](../course/day-01.md)

### `string(n)` makes a rune, not digits

```go
s := string(rune(65)) // "A"
s = strconv.Itoa(65)  // "65"
```

`string(i)` on a plain integer variable is flagged by `go vet`
(`stringintconv`). [Day 4](../course/day-04.md)

### Shadowing with `:=`

`:=` in an inner block declares new variables, even if names match outer
ones.

```go
func load(path string) (cfg Config, err error) {
	if path != "" {
		cfg, err := parse(path) // new cfg and err, scoped to the if
		if err != nil {
			return cfg, err
		}
	}
	return cfg, err // the outer ones: still zero
}
```

[Day 1](../course/day-01.md)

### `init()` order is implicit

Imported packages initialize first, then package-level variables in
dependency order. Then `init` functions run, in the order the files go to
the compiler (the `go` command sorts them by name). Keep `init` free of I/O
and cross-package side effects. Registration on `http.DefaultServeMux` is
the classic surprise. [Day 1](../course/day-01.md)

### Struct field order costs memory, and adjacent hot fields share cache lines

Go doesn't reorder fields. Padding follows C rules, and two counters
written by different cores in one 64-byte line (128 on Apple silicon)
false-share.

```go
type bad struct {  // 24 bytes
	a bool
	b int64
	c bool
}
type good struct { // 16 bytes
	b int64
	a bool
	c bool
}
```

[Day 19](../course/day-19.md)

## Slices, maps and strings

### `append` can write into someone else's array

```go
a := make([]int, 3, 10)
b := append(a[:1], 99) // cap allows it: writes a[1]
fmt.Println(a)         // [0 99 0]
_ = b
```

If a function appends to a slice it was given, it may overwrite the
caller's elements. Hand out `s[:n:n]` or a `slices.Clone` when that matters.
[Day 4](../course/day-04.md)

### `range` copies the element

```go
for _, acct := range accounts {
	acct.Balance = 0 // modifies a copy
}
for i := range accounts {
	accounts[i].Balance = 0 // modifies the element
}
```

Ranging over an array (not a slice) copies the whole array first.
[Day 4](../course/day-04.md)

### Map iteration order is random, and concurrent writes are fatal

The runtime randomizes iteration order on purpose, so tests that depend on
it flake. Concurrent writes, or a write during a read, can stop the
program with `fatal error: concurrent map writes` (or `concurrent map read
and map write`), which `recover` can't catch.
[Day 4](../course/day-04.md), [Day 19](../course/day-19.md)

### Writing to a nil map panics

```go
var m map[string]int
_ = m["a"] // 0: reads are fine
m["a"]++   // panic: assignment to entry in nil map
```

[Day 4](../course/day-04.md)

### Indexing a string gives bytes

```go
s := "¥100"
len(s)            // 5: "¥" is two bytes in UTF-8
s[0]              // 0xC2, a byte
for i, r := range s {
	fmt.Println(i, string(r)) // 0 ¥, 2 1, 3 0, 4 0
}
```

[Day 4](../course/day-04.md)

### A nil slice encodes as `null`

`encoding/json` marshals a nil slice as `null` and an empty one as `[]`.
Clients in other languages often care. Initialize with `[]T{}` when the API
promises an array. [Day 22](../course/day-22.md)

## Interfaces and methods

### Typed nil in an interface is not nil

```go
func find() error {
	var e *NotFoundError // nil pointer
	return e             // non-nil error: the type word is set
}
```

An interface is nil only when both its type and data words are nil. Return
a literal `nil` on success. [Day 7](../course/day-07.md)

### Method sets and addressability

```go
type Counter struct{ n int }

func (c *Counter) Inc() { c.n++ }

var _ interface{ Inc() } = Counter{} // compile error: Inc has a pointer receiver
m := map[string]Counter{}
m["a"].Inc()                         // compile error: map elements aren't addressable
```

`Counter` doesn't have `Inc` in its method set. `*Counter` does. Store
pointers in the map, or read, modify and write back.
[Day 7](../course/day-07.md)

## Control flow and `defer`

### Defer arguments are evaluated immediately, and defers run at function exit

```go
start := time.Now()
defer log.Println("took", time.Since(start))           // evaluated now: logs ~0s
defer func() { log.Println("took", time.Since(start)) }() // evaluated at exit

for _, name := range files {
	f, err := os.Open(name)
	if err != nil {
		return err
	}
	defer f.Close() // runs when the function returns, not per iteration
}
```

Defers run in LIFO order. In a loop, move the body into a function so each
iteration's defer runs on time. [Day 10](../course/day-10.md)

### Loop variables: per iteration since Go 1.22

Before Go 1.22, a `for` loop had one variable for all iterations, so
goroutines and closures that captured it all saw the last value. With
`go 1.22` or later in `go.mod`, each iteration gets its own variable. The
`go` line decides, so a module that still declares an older version keeps
the old behavior, and old code you read may still have `v := v` lines.
[Day 4](../course/day-04.md), [Day 13](../course/day-13.md)

## Errors and panics

### Comparing errors with `==`

```go
if err == ErrNotFound { ... }          // breaks as soon as anyone wraps it
if errors.Is(err, ErrNotFound) { ... } // walks the wrap chain
```

The same goes for type assertions on errors: use `errors.AsType`.
[Day 1](../course/day-01.md)

### A panic in any goroutine crashes the process

`recover` only works in a deferred call in the goroutine that panicked.
`net/http` recovers panics in handlers, but goroutines you start yourself
aren't covered, and grpc-go doesn't recover handler panics unless you add a
recovery interceptor. [Day 10](../course/day-10.md),
[Day 13](../course/day-13.md)

## Concurrency

### Copying a `sync.Mutex`

```go
type Cache struct {
	mu sync.Mutex
	m  map[string]string
}

func (c Cache) Get(k string) string { // value receiver: locks a copy
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.m[k]
}
```

Use a pointer receiver. `go vet`'s `copylocks` check reports this.
[Day 19](../course/day-19.md)

### `sync.Mutex` isn't reentrant, and `RWMutex` read locks don't nest safely

Locking a `Mutex` twice in one goroutine deadlocks. Taking `RLock` twice can
deadlock too if a writer arrives in between, because a waiting writer
blocks new readers. [Day 19](../course/day-19.md)

### Goroutine leaks on blocked channels

```go
func first(ctx context.Context) (Result, error) {
	ch := make(chan Result) // unbuffered
	go func() { ch <- slowCall() }() // blocks forever if we return on ctx.Done
	select {
	case r := <-ch:
		return r, nil
	case <-ctx.Done():
		return Result{}, ctx.Err()
	}
}
```

`make(chan Result, 1)` fixes it: the sender always has room. Test for leaks
with goleak. [Day 16](../course/day-16.md)

### Closing a channel from the receiver

Only the sender knows when it's done, so the sender closes. A receiver that
closes makes the next send panic. With several senders, close after a
`WaitGroup` says they've all finished, or signal with a separate `done`
channel or a context. [Day 13](../course/day-13.md)

### Unbuffered vs buffered channels

An unbuffered send completes only when a receiver takes the value: it's a
synchronization point. A buffered send completes when there's room. Adding
a buffer to "fix" a deadlock usually just postpones it until the buffer
fills. [Day 13](../course/day-13.md)

### `select` picks randomly among ready cases

There's no priority by case order. To prefer cancellation, check
`ctx.Done()` in a non-blocking `select` first, or check `ctx.Err()` before
the main `select`. [Day 13](../course/day-13.md)

### `time.After` in a loop

```go
for {
	select {
	case m := <-msgs:
		handle(m)
	case <-time.After(30 * time.Second): // new timer per iteration; resets on every message
		return
	}
}
```

Since Go 1.23, in modules that declare `go 1.23` or later, the GC can
collect an unreferenced timer even if it hasn't fired. So this is no longer
a leak. It still allocates a timer per message, and it's an idle timeout,
not a deadline. Use one `time.NewTimer` with `Reset`, or a context deadline.
[Day 16](../course/day-16.md)

### `WaitGroup.Add` inside the goroutine

```go
for _, j := range jobs {
	go func() {
		wg.Add(1) // races with wg.Wait, which may return early
		defer wg.Done()
		run(j)
	}()
}
wg.Wait()
```

Call `Add` before `go`, or use `wg.Go(func() { run(j) })` (Go 1.25). Go 1.25's
`go vet` reports the misplaced `Add`. [Day 16](../course/day-16.md)

### A context that isn't passed along

`context.Background()` deep in a call chain, `db.Query` instead of
`QueryContext`, `http.NewRequest` instead of `NewRequestWithContext`: each
one drops the caller's deadline and cancellation. For work that must
outlive the request, use `context.WithoutCancel(ctx)` instead of
`Background`, so values like trace IDs survive. [Day 16](../course/day-16.md)

## Time

### Comparing `time.Time` with `==`

`==` compares the wall clock, the monotonic reading and the location
pointer, so two values for the same instant can differ. Use `t.Equal(u)`,
and don't use `time.Time` as a map key without normalizing it (for example
`t.UTC().Round(0)`). [Day 19](../course/day-19.md)

## net/http and JSON

### Response bodies must be closed, and drained for reuse

```go
resp, err := client.Do(req)
if err != nil {
	return err
}
defer func() {
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20)) // let HTTP/1.x reuse the connection
	_ = resp.Body.Close()
}()
```

An unclosed body leaks the connection. An undrained one stops it from going
back to the pool. [Day 22](../course/day-22.md)

### `http.Client` has no timeout by default

`http.DefaultClient` and a zero `http.Client{}` wait forever on a hung
server. Set `Timeout`, use request contexts with deadlines, create one
client and reuse it, and raise `Transport.MaxIdleConnsPerHost` (default 2)
for busy upstreams. [Day 22](../course/day-22.md)

### `DefaultServeMux` exposes pprof

`import _ "net/http/pprof"` registers `/debug/pprof/` on
`http.DefaultServeMux`. If your public server uses a `nil` handler, it now
serves heap dumps and CPU profiles to the internet. Use your own mux for
public traffic and register pprof handlers explicitly on a localhost-only
admin server. [Day 22](../course/day-22.md)

### `encoding/json` is lenient

Version 1 of `encoding/json` has four surprises:

- It matches object keys to struct fields case-insensitively (`"AMOUNT"`
  fills `Amount`).
- It accepts duplicate keys, and the last one wins.
- It ignores unknown fields unless you call `DisallowUnknownFields`.
- It decodes numbers into `any` as `float64`, losing precision above 2^53.

Decode into typed structs with a size-limited reader.
[Day 22](../course/day-22.md)
