# Quick-fire fundamentals

Phone screens and the first round at IT services firms tend to be a fast
run of short questions. These 49 cover what comes up most. Read the question,
answer out loud in one or two sentences, then open it to check. Each answer
links to the day that covers it properly.

!!! tip "How to use this page"
    Do a full pass the night before a screen. Anything you hesitate on, go
    back to the day page, not just the answer here. A screen often follows
    up with "why?", and the day page has the why.

## Language basics

??? question "What are the zero values, and which ones are usable as-is?"
    Numbers `0`, strings `""`, bools `false`, and `nil` for pointers,
    slices, maps, channels, functions and interfaces. Structs are zero field
    by field. A nil slice works with `len`, `range` and `append`. A nil map
    can be read but not written. `var mu sync.Mutex` and
    `var b strings.Builder` are ready to use. [Day 1](../course/day-01.md)

??? question "Does Go convert between numeric types implicitly?"
    Never, not even `int32` to `int64`. `a + b` with mismatched types is a
    compile error. Untyped constants are the exception: `x * 2` works for
    any numeric `x` because the constant `2` takes on `x`'s type.
    [Day 1](../course/day-01.md)

??? question "What happens on signed integer overflow?"
    It wraps in two's complement, and the behavior is defined by the spec:
    no panic, no UB. Integer division by zero at run time does panic, and
    constant expressions that overflow are compile errors.
    [Day 1](../course/day-01.md)

??? question "When do deferred calls run, and when are their arguments evaluated?"
    When the surrounding function returns (normally or by panic), in LIFO
    order. Arguments are evaluated at the `defer` statement, not at exit. A
    deferred closure sees variables as they are at exit and can change named
    results. [Day 10](../course/day-10.md)

??? question "What changed about loop variables in Go 1.22?"
    Each iteration of a `for` loop now gets a fresh variable, so closures
    and goroutines no longer share one. It applies to modules whose `go.mod`
    says `go 1.22` or later. Older modules keep the old semantics.
    [Day 4](../course/day-04.md)

??? question "Value receiver or pointer receiver?"
    Pointer if the method mutates the receiver, the type is large, or it
    contains something that mustn't be copied (a `sync.Mutex`). Value for
    small immutable types like `money.Amount`. Don't mix both on one type
    without a reason. [Day 1](../course/day-01.md)

??? question "What's in the method set of `T` vs `*T`?"
    `T` has only value-receiver methods. `*T` has both. So a `T` value
    doesn't satisfy an interface that needs a pointer method. Calling
    `v.PtrMethod()` on an addressable `v` still works because the compiler
    takes `&v`, but map elements aren't addressable.
    [Day 7](../course/day-07.md)

## Slices, maps and strings

??? question "What is a slice, physically?"
    A three-word header: pointer to a backing array, length and capacity.
    Passing a slice copies the header, not the elements, so callee and
    caller share the array. [Day 4](../course/day-04.md)

??? question "When does `append` allocate, and why does that cause bugs?"
    Only when length would exceed capacity. Then it allocates a bigger array
    (roughly doubling for small slices, growing more slowly for large ones)
    and copies. Otherwise it writes into the shared array, so an `append` on
    one slice can overwrite elements another slice still sees.
    [Day 4](../course/day-04.md)

??? question "What does `s[a:b:c]` do?"
    A full slice expression: elements `a` to `b`, with capacity capped at
    `c-a`. Handing out `s[:n:n]` forces the next `append` to reallocate, so
    the receiver can't scribble on your tail. [Day 4](../course/day-04.md)

??? question "Is map iteration order stable?"
    No. The spec leaves it unspecified and the runtime randomizes it on
    purpose. For deterministic output, sort the keys:
    `slices.Sorted(maps.Keys(m))`. [Day 4](../course/day-04.md)

??? question "Can several goroutines write to a map?"
    Not without a lock. The runtime detects some concurrent writes and stops
    with `fatal error: concurrent map writes`, which `recover` can't catch.
    Use a mutex, or `sync.Map` for its narrow use cases.
    [Day 19](../course/day-19.md)

??? question "What can you do with a nil map?"
    Read (zero value), `len`, `range` and `delete` all work. Writing panics:
    `assignment to entry in nil map`. [Day 4](../course/day-04.md)

??? question "What is a Go string?"
    An immutable sequence of bytes (pointer plus length), conventionally
    UTF-8. `len(s)` counts bytes, `s[i]` is a byte, and `range s` decodes
    runes and yields each rune's byte offset. [Day 4](../course/day-04.md)

??? question "How are maps implemented since Go 1.24?"
    As Swiss tables: slots in groups of eight with a control word of hash
    bits that's probed a group at a time. Large maps are split into
    independent tables that grow separately, so growth doesn't rehash the
    whole map at once. [Day 4](../course/day-04.md)

## Interfaces and generics

??? question "How is an interface value laid out?"
    Two words. A non-empty interface (`iface`) holds an itab pointer (type
    plus method table, like a vtable) and a data pointer. The empty
    interface (`eface`, `any`) holds a type pointer and a data pointer.
    [Day 7](../course/day-07.md)

??? question "Why can an `error` holding a nil pointer be non-nil?"
    An interface is nil only if both words are nil. Returning a nil
    `*MyError` as `error` sets the type word, so `err != nil` is true. On
    success, `return nil` literally. [Day 7](../course/day-07.md)

??? question "How does a type implement an interface?"
    Implicitly, by having the methods. There's no `implements`. To get a
    compile-time check, write `var _ io.Reader = (*T)(nil)`.
    [Day 7](../course/day-07.md)

??? question "Is embedding inheritance?"
    No. Embedding promotes the inner type's fields and methods. But a
    promoted method's receiver is still the inner value, so there's no
    virtual dispatch back into the outer type. It's composition with
    shorthand. [Day 7](../course/day-07.md)

??? question "How are generics compiled?"
    By GC-shape stenciling with dictionaries: one instantiation per memory
    shape (all pointer types share one), with type-specific details passed
    in a hidden dictionary. Less code bloat than C++ templates, but calls
    through a type parameter's methods can be indirect and harder to
    inline. [Day 7](../course/day-07.md)

## Errors

??? question "`errors.Is` vs `errors.As` vs `errors.AsType`?"
    `Is` walks the wrap chain looking for an error equal to a target (or one
    whose `Is` method says yes). `As` finds the first error assignable to a
    target type through an out-pointer. `errors.AsType[T]` (Go 1.26) does
    the same generically and returns `(T, bool)`. [Day 1](../course/day-01.md)

??? question "`%w` vs `%v` in `fmt.Errorf`?"
    `%w` wraps, so `errors.Is` and `errors.As` can still reach the cause.
    `%v` flattens it to text. Use `%v` on purpose to hide an
    implementation detail. A format can hold several `%w` since Go 1.20.
    [Day 1](../course/day-01.md)

??? question "What happens when a goroutine panics?"
    The panic unwinds that goroutine's stack, running its defers. If none of
    them recovers, the whole program crashes, whatever other goroutines are
    doing. `recover` only works in a deferred function of the panicking
    goroutine. [Day 10](../course/day-10.md)

??? question "When is `panic` the right tool?"
    For bugs and impossible states: a violated invariant, a programming
    error at init. Never for bad input or I/O failures. Those are `error`
    values. [Day 1](../course/day-01.md)

## Concurrency

??? question "Closed and nil channels: what do send, receive and close do?"
    Send on a closed channel panics. Close of a closed or nil channel
    panics. Receive from a closed channel drains the buffer, then returns
    the zero value with `ok == false`. Send or receive on a nil channel
    blocks forever. [Day 13](../course/day-13.md)

??? question "How does `select` choose, and what does `default` do?"
    If several cases are ready, it picks one uniformly at random, so there's
    no priority. `default` runs when nothing is ready, making the `select`
    non-blocking. A nil channel's case is never ready, which is how you
    disable a case. [Day 13](../course/day-13.md)

??? question "How big is a goroutine's stack?"
    It starts small: 2 KiB by default, though the runtime may start it at
    the average size it has observed. It grows by copying to a larger
    contiguous stack, and adjusting pointers. It can shrink during GC. [Day
    13](../course/day-13.md)

??? question "What's the default `GOMAXPROCS`?"
    The number of logical CPUs the process may use. Since Go 1.25 on Linux
    it also respects the cgroup CPU limit and updates if the limit changes,
    which makes `go.uber.org/automaxprocs` legacy.
    [Day 13](../course/day-13.md)

??? question "Is `sync.Mutex` reentrant?"
    No. Locking it twice from the same goroutine deadlocks. It also has no
    owner: another goroutine may unlock it, which is legal and almost
    always a design smell. [Day 19](../course/day-19.md)

??? question "What does `sync.WaitGroup.Go` do?"
    Added in Go 1.25, `wg.Go(f)` does the `Add(1)`, starts `f` in a
    goroutine and calls `Done` when it returns. It removes the classic bug
    of calling `Add` inside the goroutine. [Day 16](../course/day-16.md)

??? question "How does context cancellation propagate?"
    Contexts form a tree. Cancelling one closes its `Done` channel and
    cancels all its children. Code stops only if it checks `ctx.Done()` or
    passes `ctx` to calls that do. Always call the `cancel` function you get
    back (vet's `lostcancel` checks). [Day 16](../course/day-16.md)

??? question "What memory ordering do `sync/atomic` operations have?"
    Sequentially consistent, always. There's no relaxed or acquire/release
    choice like C++'s `memory_order`. Prefer the typed values
    (`atomic.Int64`, `atomic.Pointer[T]`). [Day 19](../course/day-19.md)

??? question "What does `-race` find, and what does it miss?"
    Data races that actually occur during the run, using the ThreadSanitizer
    runtime. It misses races on paths your tests don't execute, and it adds
    a lot of CPU and memory overhead, so it's for tests and canaries.
    [Day 13](../course/day-13.md)

## Memory and GC

??? question "How does Go decide stack or heap?"
    Escape analysis, at compile time. A value goes to the heap if it may
    outlive its function. For example: returned by pointer, stored in a
    global, captured and kept, too large, or (in many cases) converted to an
    interface. `go build -gcflags=-m` prints the decisions. [Day
    10](../course/day-10.md)

??? question "What do `GOGC` and `GOMEMLIMIT` control?"
    `GOGC` (default 100) sets how much the heap may grow over the live heap
    before the next cycle. `GOMEMLIMIT` is a soft memory limit: as total
    memory nears it, the GC runs more often. In a container, set
    `GOMEMLIMIT` a little below the memory limit. [Day 10](../course/day-10.md)

??? question "What is the Green Tea GC?"
    The default collector in Go 1.26. It's still concurrent, non-moving and
    non-generational. Green Tea changes marking to scan small objects a
    memory span at a time, which improves locality and cuts GC CPU on many
    workloads. [Day 10](../course/day-10.md)

??? question "When does `sync.Pool` help?"
    For short-lived, frequently allocated objects such as buffers on a hot
    path. Pools are per-P and are cleared over GC cycles, so they're a cache
    for reuse, never a place to keep anything that must survive.
    [Day 10](../course/day-10.md)

## Standard library and net/http

??? question "What's wrong with `http.DefaultClient`?"
    It has no timeout, so a hung server holds your goroutine and connection
    indefinitely. Create one `http.Client` with a `Timeout` and a tuned
    `Transport`, share it (it's safe for concurrent use), and close and
    drain response bodies so connections get reused.
    [Day 22](../course/day-22.md)

??? question "Which `http.Server` timeouts should you set?"
    `ReadHeaderTimeout`, `ReadTimeout`, `WriteTimeout` and `IdleTimeout`.
    All default to zero, which means no timeout and an easy slow-client
    attack. [Day 22](../course/day-22.md)

??? question "What did Go 1.22 add to `ServeMux`?"
    Method and wildcard patterns, such as
    `mux.HandleFunc("POST /v1/payments/{id}/capture", h)`, with
    `r.PathValue("id")` to read the segment. The most specific pattern wins.
    [Day 22](../course/day-22.md)

??? question "What does `http.Server.Shutdown` do?"
    Closes the listeners, closes idle connections, and waits for active
    requests to finish or for its context to expire. `ListenAndServe`
    returns `http.ErrServerClosed` immediately, so wait for `Shutdown`
    before exiting. [Day 38](../course/day-38.md)

## Testing and tooling

??? question "What's a table-driven test?"
    A slice of cases (inputs and expected outputs) and one loop that runs
    each with `t.Run(tc.name, ...)`. Adding a case is one line, and failures
    name the case. [Day 1](../course/day-01.md)

??? question "How do you write a benchmark in Go 1.24 and later?"
    `for b.Loop() { ... }` inside `func BenchmarkX(b *testing.B)`. Setup
    before the loop isn't timed, and the loop body isn't optimized away.
    Run with `-benchmem` and compare runs with `benchstat`.
    [Day 4](../course/day-04.md)

??? question "What does `go vet` catch?"
    Suspicious code that compiles: printf format mismatches, copied locks,
    lost `cancel` functions, unreachable code, bad struct tags, and since
    Go 1.25 a misplaced `WaitGroup.Add`. golangci-lint adds staticcheck and
    more. [Day 1](../course/day-01.md)

??? question "How do you fuzz in Go?"
    Write `func FuzzX(f *testing.F)`, seed it with `f.Add`, and run
    `go test -fuzz=FuzzX`. Failing inputs are saved under
    `testdata/fuzz/` and replay as normal tests from then on.
    [Day 1](../course/day-01.md)

??? question "What is `testing/synctest` for?"
    Testing concurrent, time-dependent code without real sleeps. Inside
    `synctest.Test`, goroutines run in a bubble with a fake clock that
    advances only when every goroutine in the bubble is blocked.
    `synctest.Wait` waits for that point. GA since Go 1.25.
    [Day 16](../course/day-16.md)

## Modules

??? question "What do the `go` and `toolchain` lines in `go.mod` mean?"
    `go 1.26.0` is the minimum Go version and the language version for the
    module. An older toolchain won't build it (with `GOTOOLCHAIN=auto` it
    downloads a newer one instead). `toolchain go1.26.11` names the
    toolchain to use when this is the main module, subject to
    `GOTOOLCHAIN`. [Day 1](../course/day-01.md)

??? question "How does Go pick dependency versions?"
    Minimal version selection: for each module it takes the highest of the
    minimum versions that anyone requires, never a newer release just
    because it exists. `go.sum` pins checksums, verified against the public
    checksum database. [Day 1](../course/day-01.md)

??? question "What are `internal/` packages and `tool` directives?"
    Packages under `internal/` can only be imported from within the tree
    rooted at its parent. `tool` lines in `go.mod` (Go 1.24) track
    developer tools like `stringer` as dependencies, run with
    `go tool stringer`. [Day 1](../course/day-01.md)
