# Day 4 · Memory, GC and profiling

No new features today. You measure `Post`, find out where each of its
allocations comes from, and cut them from 8 to 3 per call, with a test that
keeps them there. Along the way you learn how Go decides between stack and
heap, how its garbage collector paces itself, and the Go versions of
destructors, weak pointers and exceptions. The C++ to unlearn: you don't
choose stack or heap in Go. The compiler does, and your job is to check its
decision.

| | Session | What you do |
|---|---|---|
| S1 | [Concepts](#s1-concepts) | Escape analysis, the GC, `GOGC` and `GOMEMLIMIT`, `sync.Pool`, weak pointers and cleanups, `defer`, `panic` |
| S2 | [Internals and gotchas](#s2-internals-and-gotchas) | Benchmark hygiene, hidden allocations, memory that doesn't come back |
| S3 | [Build: baseline](#s3-baseline) | Sync the budget test, record `before.txt`, read `-gcflags=-m` and a heap profile |
| S4 | [Build: cut allocations](#s4-cut-allocations) | Rewrite `Post` and `validate` with stack arrays and one copy |
| S5 | [Build: compare and profile](#s5-compare-and-profile) | `after.txt`, benchstat, the flame graph, commit |
| S6 | [Drill](#s6-drill) | Memory growth with periodic p99 spikes |

**By the end of today** `go test -race ./...` is green including the
allocation budget, `bench/benchstat.txt` shows the improvement with
p-values, and you can read `-gcflags=-m` output and a heap profile and say
why each allocation happens.

| C++ you know | Go you'll use today |
|---|---|
| `new`/`delete`, stack objects | Escape analysis picks stack or heap |
| Destructors, RAII | `defer` and `Close`; `runtime.AddCleanup` as a safety net |
| `std::weak_ptr` | `weak.Pointer[T]` |
| Exceptions | `panic` and `recover`, for bugs only |
| Object pools, free lists | `sync.Pool` |
| perf, heaptrack, jemalloc profiling | pprof CPU and heap profiles |
| Comparing Google Benchmark runs | `benchstat` |

---

## S1 · Concepts {#s1-concepts}

20 minutes. Read, and run the snippets that look surprising.

### Stack or heap: the compiler decides

<div class="illo" data-illo="escape"></div>

You don't choose the stack or the heap: the compiler does. A value stays in
its function's frame unless it might outlive it, in which case it's allocated
on the heap and the garbage collector frees it later. Ask with `-gcflags=-m`.

??? info "What's happening"
    In C++ you choose: a local lives on the stack, `new` puts it on the heap,
    and using a local's address after the function returns is undefined
    behavior. In Go, `&x`,
    `new(T)` and `make` don't decide anything. At compile time, **escape
    analysis** proves whether a value can outlive its stack frame. If it can't,
    the value stays on the stack, whatever syntax created it. If it might, the
    compiler moves it to the heap.

    === "C++"

        ```cpp
        Amount* make_amount() {
          Amount a{5};
          return &a;                 // dangling: any use by the caller is UB
        }
        Amount* make_amount_ok() {
          return new Amount{5};      // you chose the heap; someone must delete it
        }
        ```

    === "Go"

        ```go
        func makeAmount() *Amount {
            a := Amount{minor: 5}
            return &a // fine: -gcflags=-m reports "moved to heap: a"
        }

        func onStack() int64 {
            a := Amount{minor: 5}
            p := &a        // taking the address doesn't force the heap
            return p.minor // p never outlives the frame, so a stays on the stack
        }
        ```

    Ask the compiler with `-gcflags=-m`. These are its actual messages for the
    snippets in this section:

    ```go
    var sink []*Amount

    func keep(a *Amount) { sink = append(sink, a) } // leaking param: a (stored in a global)

    func show(x int) { fmt.Println(x) } // x escapes to heap (boxed into fmt's ...any)

    func counter() func() int {
        n := 0
        return func() int { n++; return n } // moved to heap: n; func literal escapes to heap
    }

    func scratch(n int) int {
        buf := make([]int, n) // does not escape
        return len(buf)
    }
    ```

    What escapes, in practice: pointers that are returned or stored in
    something on the heap (a global, a map, a struct that escapes); values
    converted to an interface when the callee might keep them, which includes
    every `fmt` argument; variables captured by a closure that escapes; and
    slices that are too large, or whose size isn't known. That last rule keeps
    loosening. Go 1.25 gives small variable-size `make` calls a 32-byte stack
    buffer (hence `scratch` above), and Go 1.26 does the same at `append`
    sites. Check with `-m` rather than guessing.

    The vocabulary: `moved to heap: x` (a variable), `... escapes to heap` (an
    expression's allocation), `does not escape`, `leaking param: p` (the
    parameter flows somewhere: to a result, or to the heap), and `can inline`.

### The garbage collector

<div class="illo" data-illo="gc-mark"></div>

The collector paints. Starting from the roots it marks every reachable object,
grey while it still has to look inside and black once it has, while your
program keeps running. What's still white at the end is garbage.

??? info "What's happening"
    Go's collector is concurrent, non-moving, tri-color mark-sweep. The mark
    phase runs alongside your goroutines; a **write barrier**, active only
    while marking, records pointer writes so the GC doesn't miss a live object.
    Two short stop-the-world pauses bracket the mark phase, and sweeping is
    done lazily afterwards. Because objects never move, pointers stay valid
    (for cgo and `unsafe` too), and there's no compaction: fragmentation is
    contained by the allocator's size classes, the same idea as tcmalloc.

    Go 1.26 made the **Green Tea** collector the default. It batches marking
    work by memory page instead of chasing pointers one object at a time, which
    improves locality for small objects. The release notes expect 10–40% less
    GC overhead in programs that use the GC heavily. It can be disabled at
    build time with `GOEXPERIMENT=nogreenteagc`, an opt-out planned to go away
    in Go 1.27.

    The cost model to keep in your head: each cycle costs roughly the live heap
    to mark, and the number of cycles grows with your **allocation rate**.
    Allocate less and the GC runs less. That's what today's build does.

### `GOGC` and `GOMEMLIMIT`

<div class="illo" data-illo="gogc"></div>

`GOGC` decides how far the heap may grow past the live data before the next
cycle; `GOMEMLIMIT` caps that growth when memory is tight. Change them and
watch the cycles.

??? info "What's happening"
    `GOGC` (default 100) sets the heap goal: the next cycle starts when the
    heap has grown by 100% over what was live after the last one. `GOGC=200`
    runs the GC roughly half as often and uses more memory; `GOGC=off` turns it off
    unless a memory limit is set.

    `GOMEMLIMIT` (Go 1.19) is a soft limit on the memory the Go runtime
    manages: heap, stacks and runtime structures, not memory allocated by C
    code. As total memory approaches it, the GC runs more often, whatever
    `GOGC` says. The risk is a live heap close to the limit: the GC would run
    continuously. The runtime caps the CPU the GC may use in that state, so you
    get a slowdown rather than a full stall, but you still get a slowdown. In a
    container, set `GOMEMLIMIT` somewhat below the container's memory limit
    (Day 14). Both knobs are also settable at run time with
    `debug.SetGCPercent` and `debug.SetMemoryLimit`.

    Watch the GC with `GODEBUG=gctrace=1`, one line per cycle. One line from a
    benchmark run on the author's machine:

    ```text
    gc 1 @0.004s 2%: 0.057+0.58+0.081 ms clock, 0.68+0.13/0.34/0.074+0.97 ms cpu, 3->4->0 MB, 4 MB goal, 0 MB stacks, 0 MB globals, 12 P
    ```

    Cycle 1, 4 ms after start, 2% of CPU spent in GC so far. The three clock
    times are the stop-the-world sweep termination, the concurrent mark, and
    the stop-the-world mark termination: the pauses are the first and last,
    well under a millisecond here. Then the heap size at the start of the
    cycle, at the end, and what was live, followed by the goal.

### The pacer and mark assists

The **pacer** starts each cycle early enough that marking finishes before
the heap reaches its goal, using background mark workers on part of the
CPU. If your goroutines allocate faster than marking progresses, the
runtime makes an allocating goroutine do marking work itself before its
allocation proceeds. That's a **mark assist**: latency added to whichever
request happened to allocate at the wrong moment. It shows up in CPU
profiles as `runtime.gcAssistAlloc`. The cure is the same as always:
allocate less on the hot path.

### `sync.Pool`

A `sync.Pool` caches reusable objects. Each P (Day 5) has its own local
cache, so `Get` and `Put` are cheap. Pools are cleared across GC cycles
through a victim cache: an object survives one cycle in the victim area and
is dropped in the next, so a pool never pins memory forever.

```go
var bufPool = sync.Pool{New: func() any { return new(bytes.Buffer) }}

func render(p *payment.Payment) []byte {
    buf := bufPool.Get().(*bytes.Buffer)
    buf.Reset()
    defer bufPool.Put(buf)
    fmt.Fprintf(buf, "%s %v", p.ID, p.Status)
    return bytes.Clone(buf.Bytes()) // the caller must not keep pool memory
}
```

Pool pointers, not values: `Put` takes an `any`, so putting a non-pointer
value boxes it, which allocates (staticcheck's SA6002 flags it). Don't pool
huge buffers blindly: one 10 MB request leaves 10 MB buffers in the pool,
so drop oversized ones instead of putting them back. And a pool only helps
when you get the object back. If ownership passes to the caller, as with
the postings `Post` returns, there's nothing to `Put`.

### Weak pointers and cleanups

Go 1.24 added `weak.Pointer[T]` and `runtime.AddCleanup`:

=== "C++"

    ```cpp
    auto f = std::make_shared<File>(fd);
    std::weak_ptr<File> w = f;
    if (auto alive = w.lock()) { /* use it */ }
    // ~File() runs deterministically when the last shared_ptr goes away
    ```

=== "Go"

    ```go
    f := &File{fd: fd}
    w := weak.Make(f) // doesn't keep f alive
    if v := w.Value(); v != nil { /* still alive */ }

    // A safety net, not a destructor: runs at some point after f is unreachable.
    runtime.AddCleanup(f, func(fd int) { syscall.Close(fd) }, f.fd)
    ```

`weak.Pointer` is for caches and canonicalization maps: `Value` returns nil
once the object is collected. There are no reference counts, so nothing to
break cycles for. A cleanup runs on a separate goroutine at some point
after the object becomes unreachable, in no particular order, and possibly
never if the program exits first. Its argument must not be or reference the
object itself, or the object can never become unreachable (the runtime
panics if you pass the same pointer). It replaces `runtime.SetFinalizer`
for most uses. It is not RAII. Deterministic cleanup in Go is
`defer f.Close()`; a cleanup only catches the case where someone forgot.

### `defer`

`defer` schedules a call to run when the **function** returns, not when the
scope ends. Deferred calls run last-in, first-out, and their arguments are
evaluated at the `defer` statement:

```go
func deferArgs() {
    x := 1
    defer fmt.Println("deferred x =", x) // x evaluated now
    x = 2
    for i := range 3 {
        defer fmt.Println("loop", i)
    }
}
// Output: loop 2, loop 1, loop 0, deferred x = 1
```

Since Go 1.14, the compiler open-codes the common case (a few defers, none
in a loop) as inline calls at each return, which makes `defer` nearly free.
A `defer` inside a loop is different: every iteration adds one, and they
all wait for the function to return. Move the loop body into its own
function.

### `panic` and `recover`

A `panic` unwinds the goroutine's stack, running deferred calls on the way,
much like an exception running destructors. `recover` stops it, but only
when called directly by a deferred function in the goroutine that is
panicking:

```go
func safely(fn func()) (err error) {
    defer func() {
        if r := recover(); r != nil {
            err = fmt.Errorf("panic: %v\n%s", r, debug.Stack())
        }
    }()
    fn()
    return nil
}
```

An unrecovered panic in **any** goroutine terminates the whole process,
just as an exception escaping a `std::thread` calls `std::terminate`.
`net/http` recovers panics per request, so one bad handler doesn't take the
server down, but goroutines you start from a handler aren't covered. Panics
are for bugs: a violated invariant, an impossible state. Expected failures
are `error` values (Day 1).

!!! example "Try it: defer order and recover"
    Deferred calls run last-in first-out, and a deferred `recover` turns a
    panic into an error through a named result. Press **Run**, or **Edit**
    to change it first.

    ```go title="examples/tryit/day04-defer/main.go"
    --8<-- "examples/tryit/day04-defer/main.go"
    ```

---

## S2 · Internals and gotchas {#s2-internals-and-gotchas}

20 minutes.

### Benchmark hygiene

- **Always pass `-benchmem`** (or call `b.ReportAllocs`). Without it you
  see time only, and allocations are usually what explains the time.
- **One run is an anecdote.** Run 6–10 times with `-count` and compare with
  `benchstat`, which reports the median, a 95% confidence interval and a
  p-value for the difference. Today uses `-count=8`.
- **Compare like with like.** Same machine, same power state, nothing heavy
  running alongside. The first runs after a build are often slower (cold
  caches); many runs plus benchstat smooth that out.
- **Know what the benchmark's state does.** `BenchmarkPost` posts into one
  store for the whole run, so every posting and entry ID stays live and the
  heap grows. The GC's marking cost grows with it and lands in your
  numbers. That's fine for an A/B comparison; just don't read the absolute
  number as "the cost of a post".
- `-run '^$'` skips the unit tests so you only time benchmarks.

### Pinning allocations in a test

A benchmark tells you the number today. A test keeps it there.
`testing.AllocsPerRun(runs, f)` runs `f` once as a warm-up, then returns
the average allocations per call over `runs` calls, always a whole number.
It sets `GOMAXPROCS` to 1 while it measures, so other goroutines don't
pollute the count. Today's `TestPostAllocationBudget` also posts 1000
entries first, so the per-account history slices have already grown past
the doubling phase and their occasional reallocation averages out. It
skips under `-short` because, as its comment says, allocation counts get
noisy on loaded machines. A budget test is cheap insurance: the next person
who adds a `fmt.Sprintf` to the hot path finds out from CI, not from
production.

!!! info "Internals"
    A heap allocation goes through `runtime.mallocgc`: round the size up to
    a size class, take a slot from the current P's cache (`mcache`, like
    tcmalloc's per-thread caches), zero it, and sometimes pay for a mark
    assist. Then the GC marks the object in every cycle it survives and
    sweeps it once it's dead. A stack allocation is part of the frame: no
    call, and it's gone when the function returns. That's why cutting allocations often helps
    more than micro-optimizing code.

!!! example "Try it: count allocations"
    `testing.AllocsPerRun` on a few lines that look free and some that
    aren't. This one runs as `go test`. Press **Run**, or **Edit** to
    change it first.

    ```go title="examples/tryit/day04-allocs/main_test.go"
    --8<-- "examples/tryit/day04-allocs/main_test.go"
    ```

### Allocations you don't see

- **`fmt.Errorf` and `errors.New` allocate.** `-m` prints
  `&errors.errorString{...} escapes to heap` on every error line in the
  ledger. That's fine on error paths. On a hot error path, return a
  sentinel.
- **Interface boxing.** Passing a non-pointer value bigger than a word as
  `any` (a `fmt` argument, a `map[string]any` value, an interface method
  argument) usually copies it to the heap. Some small values are
  special-cased, such as zero-size values and small integers.
- **Closures that escape** take their captured variables to the heap.
- **`[]byte(s)` and `string(b)` copy.**
- **Maps that escape.** In the Day 3 profile below, each `make(map...)` in
  `Totals` plus its first insert is two allocations.
- **Returning memory** costs an allocation: a slice or pointer that leaves
  the function has to live on the heap. That's the price of an API that
  hands data to the caller, and the reason `Post` can't get below one
  allocation for its result.

The flip side: **inlining moves the decision**. Escape analysis runs after
inlining, so a small constructor that returns a pointer (`NewMemStore`
reports `can inline`) is analyzed inside each caller, where the value may
not escape at all. Don't contort APIs to avoid returning pointers until
`-m` and a profile say it matters.

!!! warning "C++ instinct"
    In C++ an allocation is visible: `new`, `make_unique`, a container
    growing. In Go the same line, `fmt.Println(x)`, allocates or doesn't
    depending on escape analysis of code you can't see. Don't reason about
    allocations from the source alone. Measure with `-benchmem`, explain
    with `-gcflags=-m`, and confirm with a heap profile.

### Memory that doesn't come back

- **A small subslice pins its whole array.** `hdr := buf[:64]` keeps all of
  `buf` alive. `slices.Clone(buf[:64])` keeps 64 bytes. The same goes for
  substrings, fixed with `strings.Clone`.
- **Maps never shrink.** A map that once held a million entries keeps the
  memory after you delete them. Copy the survivors into a new map.
- **`defer` in a loop** holds every deferred resource (files, locks) until
  the function returns.
- **RSS lags the heap.** The runtime returns freed memory to the OS
  gradually, so the process can look bigger than its live heap. Read the
  runtime's own metrics before calling it a leak.

!!! warning "C++ instinct"
    `catch (...)` around library code is a habit worth dropping. A
    `recover` that swallows panics in a library hides bugs and leaves state
    half-updated, with no stack trace. Recover only at process boundaries
    (per request, per job, per message), log the panic with its stack, and
    fail that unit of work.

---

## S3–S5 · Build {#s3-s5-build}

About 60 minutes: one session per step below.

### Start

```sh
cd ~/code/payd
"$COURSE/scripts/sync-tests.sh" 04 .
go test ./internal/ledger    # TestPostAllocationBudget fails: 8 allocations per call, budget is 3
mkdir -p bench
```

If Day 3 isn't green, catch up with `"$COURSE/scripts/checkpoint.sh" 03 .`
(commit first; it overwrites your files).

Seeing the budget test fail first matters: it proves the test measures
something before you rely on it to guard your change.

### The API to implement

No new API. The signatures are Day 3's; what changes is their cost:

```go
func (s *MemStore) Post(ctx context.Context, e Entry) (Entry, error)                // at most 3 allocations
func (s *MemStore) Balance(ctx context.Context, id AccountID) (money.Amount, error) // 0 allocations
```

The reference adds unexported helpers. Yours can differ:

```go
// pending is an account touched by an entry and its balance afterwards.
type pending struct {
    acct *account
    next money.Amount
}

// currencySum is a running per-currency total during validation.
type currencySum struct {
    currency money.Currency
    sum      money.Amount
}

// validate checks e and returns, appended to pend, every touched account
// with its balance after the entry. It modifies nothing.
func (s *MemStore) validate(e Entry, pend []pending) ([]pending, error)
```

Rules the tests check:

- Everything in `memstore_test.go` still passes: validation, all-or-nothing,
  no shared memory with the caller, `History` newest first.
- `TestPostAllocationBudget`: after 1000 warm-up posts,
  `testing.AllocsPerRun(200, ...)` for `Post` is at most 3. It's skipped
  under `-short`.
- `TestBalanceAllocationBudget`: `Balance` makes exactly 0 allocations.
- Not tested, but part of today's work: `bench/before.txt`,
  `bench/after.txt` and `bench/benchstat.txt`, committed.

### S3 · Baseline {#s3-baseline}

Record the before numbers. Eight runs of each benchmark take about 20
seconds:

```sh
go test -run '^$' -bench 'Post|Balance' -benchmem -count=8 ./internal/ledger > bench/before.txt
```

Ask the compiler what escapes:

```sh
go build -gcflags=-m ./internal/ledger 2>&1 | grep -E 'ledger.go|memstore.go'
```

The lines that matter, from the reference Day 3 code (your line numbers
and module path will differ):

```text
internal/ledger/ledger.go:102:13: make(map[go.shape.string]money.Amount) escapes to heap
internal/ledger/ledger.go:102:13: make(map[go.shape.struct { ... }]money.Amount) escapes to heap
internal/ledger/memstore.go:103:14: make(map[AccountID]money.Amount, len(deltas)) does not escape
internal/ledger/memstore.go:117:19: string(uuid.buf[:]) escapes to heap
internal/ledger/memstore.go:120:27: go.shape.[]example.com/payd/internal/ledger.Posting{} escapes to heap
internal/ledger/memstore.go:130:22: append escapes to heap
internal/ledger/memstore.go:134:27: go.shape.[]example.com/payd/internal/ledger.Posting{} escapes to heap
```

Read them in order. Both `Totals` instances (one per GC shape, Day 3)
return their map, so it escapes. Post's own `next` map doesn't escape, so
it lives on the stack. The UUID's `String` allocates its 36-byte string.
Lines 120 and 134 are the two `slices.Clone` calls, inlined. Line 130 is
the append to the per-account history, which grows by doubling and
averages out below one allocation per call after warm-up.

`-m` tells you where memory *would* go. A heap profile tells you what
actually got allocated:

```sh
go test -run '^$' -bench Post -benchmem -memprofile mem.out ./internal/ledger
go tool pprof -sample_index=alloc_objects -top mem.out
```

On the author's machine (shape names shortened):

```text
      flat  flat%   sum%        cum   cum%
   1951362 25.94% 25.94%    1951362 25.94%  example.com/payd/internal/ledger.Totals[go.shape.string]
   1887235 25.09% 51.03%    1887235 25.09%  slices.Clone[...] (inline)
   1708753 22.72% 73.74%    1708753 22.72%  example.com/payd/internal/ledger.Totals[go.shape.struct { ... }]
   1026777 13.65% 87.39%    1026777 13.65%  github.com/google/uuid.UUID.String (inline)
    884749 11.76% 99.16%     884749 11.76%  github.com/google/uuid.NewRandomFromReader
```

`alloc_objects` counts every allocation since the program started, freed
or not. (`inuse_space`, the default, shows what's live now: that's the one
for leaks.) The profiler samples, by default about once per 512 KiB
allocated, so the counts are scaled estimates; read the proportions. Add
`-list 'ledger.Totals'` to see the lines: the `make` and the first
`out[k] = sum`, two allocations per call.

So the eight are: 2 for each `Totals` map, 2 `slices.Clone` copies, the
UUID string, and one inside `github.com/google/uuid`, where
`NewRandomFromReader` passes `uuid[:]` to an `io.Reader` interface. The
callee is unknown, so the 16-byte array escapes. That one is out of your
hands.

Profiling flags leave `mem.out` (and a `ledger.test` binary) in your
current directory. Don't commit them.

### S4 · Cut allocations {#s4-cut-allocations}

The plan, all inside `memstore.go`:

1. **Replace the maps with fixed-size arrays on the stack.** An entry
   touches a handful of accounts and one or two currencies. Declare
   `var buf [8]pending` in `Post`, pass `buf[:0]` to `validate`, and let it
   `append` one `pending` per touched account. Do the same with a
   `[4]currencySum` array inside `validate`. Find an account's or a
   currency's slot with a linear scan: for two or three keys, it beats
   hashing. It's the
   `absl::InlinedVector` idea: if an entry ever touches more than 8
   accounts, `append` moves to the heap and the code stays correct.
2. **Compute balances during validation.** One pass checks each posting,
   adds it to its currency's sum and to its account's pending balance, and
   reports overflow. `Post` no longer calls `Totals` (keep `Totals`
   exported; its tests still run).
3. **Make one copy, not two.** Allocate the result slice once, set
   `EntryID` on each copied posting, and append the same `Posting` value to
   the account's history. The history stores values, so the returned slice
   shares memory with neither the caller nor the store.
4. **Leave the UUID alone.** The two remaining allocations are the ID
   string and the one inside the library.

Then:

```sh
go test ./internal/ledger
go build -gcflags=-m ./internal/ledger 2>&1 | grep memstore.go
```

In the reference, the interesting lines are now:

```text
internal/ledger/memstore.go:107:19: string(uuid.buf[:]) escapes to heap
internal/ledger/memstore.go:114:13: make([]Posting, len(e.Postings)) escapes to heap
internal/ledger/memstore.go:119:22: append escapes to heap
internal/ledger/memstore.go:172:17: append does not escape
internal/ledger/memstore.go:186:17: append escapes to heap
```

and there's no `moved to heap: buf`. Line 172 appends to the currency sums,
which never leave `validate`. Line 186 appends to `pend`, which `validate`
returns, so its growth path has to use the heap. But growth only happens
past 8 accounts, so in practice it never allocates. That's the difference
between `-m` (where memory would go) and the profile (what happened).

### S5 · Compare and profile {#s5-compare-and-profile}

Record the after numbers and compare:

```sh
go test -run '^$' -bench 'Post|Balance' -benchmem -count=8 ./internal/ledger > bench/after.txt
go run golang.org/x/perf/cmd/benchstat@v0.0.0-20261117185222-4febdb082b2c bench/before.txt bench/after.txt > bench/benchstat.txt
cat bench/benchstat.txt
```

The author's result, on an Apple M4 Pro:

```text title="bench/benchstat.txt"
--8<-- "solutions/day04/bench/benchstat.txt"
```

`Post` went from 8 to 3 allocations, 2.568 KiB to 1.337 KiB per call, and
2.078 µs to 1.095 µs (-47%). Each cell is the median of 8 runs with its 95%
confidence interval; `p=0.000` says the difference isn't noise. `Balance`
shows `~`: no significant change, as expected, since you didn't touch it.

Now look at where the time goes:

```sh
go test -run '^$' -bench Post -cpuprofile cpu.out -memprofile mem.out ./internal/ledger
go tool pprof -http=:0 cpu.out
```

Since Go 1.26 the web UI opens on the flame graph. On the author's machine,
roughly a quarter of the samples were GC marking (`runtime.gcBgMarkWorker`
down to `runtime.scanObject`), because the benchmark's store keeps every
posting live. The rest was mostly `Post` itself, `runtime.mallocgc`, the
UUID generation, and `runtime.mapassign_faststr` for the entry-ID set.
Click into `Post` and see which of those you could still remove, and which
aren't worth it. Finish with `go test -race ./...`.

**Stretch.** Pick one. (a) Try a `sync.Pool` for the returned postings
slice and explain, with a benchmark, why it can't work here: ownership
passes to the caller, so nothing ever comes back to `Put`. (b) Run the
benchmark with `GODEBUG=gctrace=1` and count the `gc` lines with
`grep -c '^gc '`, then repeat with `GOGC=off` and with
`GOGC=off GOMEMLIMIT=64MiB`. Explain each count and what happens to
ns/op.

??? example "Today's tests"

    === "alloc_test.go"

        ```go
        --8<-- "solutions/day04/internal/ledger/alloc_test.go"
        ```

    The other test files are unchanged from Day 3.

??? tip "Hint 1: account for all eight first"
    Don't optimize until the profile adds up. `-top` gives you the
    functions, and `go tool pprof -sample_index=alloc_objects -list
    'ledger.Totals' mem.out` gives you the lines. You should be able to
    write the eight down: two per `Totals` map, two clones, the UUID
    string, the UUID library. Then decide which ones `Post` can avoid.

??? tip "Hint 2: an array on the stack, a slice over it"
    ```go
    var buf [8]pending
    pend, err := s.validate(e, buf[:0])
    ```
    Inside `validate`, find or add the account with a linear scan:
    ```go
    j := 0
    for j < len(pend) && pend[j].acct != a {
        j++
    }
    if j == len(pend) {
        pend = append(pend, pending{acct: a, next: a.balance})
    }
    next, err := pend[j].next.Add(p.Amount)
    ```
    `buf` stays on the stack as long as nothing stores `pend` anywhere that
    outlives `Post`.

??? tip "Hint 3: why one copy is enough"
    Day 3 cloned once so it could set `EntryID` without writing to the
    caller's array, and again so the caller couldn't reach the stored
    slice. But the store never keeps that slice: each account's history
    gets its own copy of each `Posting` value through `append`. So make one
    slice with `make([]Posting, len(e.Postings))`, fill it from the
    caller's postings with `EntryID` set, append each value to its
    account's history, and return it.

??? tip "Hint 4: the budget still fails"
    Run `go build -gcflags=-m ./internal/ledger 2>&1 | grep memstore.go`
    and look for `moved to heap` (did `buf` or `sumsBuf` escape, say
    through a closure or a field?), for an interface conversion on the
    success path (a `fmt` call or a debug log that runs every time), and
    for a map you missed. Then take a fresh heap profile: it never lies
    about what was allocated.

??? success "Reference solution"

    === "memstore.go"

        ```go
        --8<-- "solutions/day04/internal/ledger/memstore.go"
        ```

    === "bench/before.txt"

        ```text
        --8<-- "solutions/day04/bench/before.txt"
        ```

    === "bench/after.txt"

        ```text
        --8<-- "solutions/day04/bench/after.txt"
        ```

Commit when it's green, leaving the profiles and the test binary out:

```sh
rm -f cpu.out mem.out ledger.test
git add internal bench && git commit -m "Day 4: cut Post allocations from 8 to 3"
```

---

## S6 · Drill {#s6-drill}

20 minutes. Set the timer, answer out loud as if to an interviewer (aim
for 3–4 minutes), then open the model answer and compare.

> A Go service's memory keeps growing and p99 latency spikes every few
> minutes. Walk me through how you'd diagnose it, in order.

??? note "Model answer"
    **What's being tested.** A method, not a guess: measure before
    touching code, separate memory growth from latency, know which Go tool
    answers which question, and verify the fix.

    **Senior-level outline.**

    1. **Confirm with metrics first.** Compare RSS with the Go heap
       (`runtime/metrics` or the `go_memstats_*` and runtime metrics on
       `/metrics`), GC cycle count and frequency, and goroutine count, all
       over time. Line the p99 spikes up against those graphs.
    2. **Which memory is growing?** Go heap, goroutine stacks, or memory
       outside the Go heap (cgo, `mmap`)? If RSS grows and the heap
       doesn't, look outside the Go runtime. If the goroutine count grows,
       it's a goroutine leak (Day 6): take a goroutine profile and see
       where they're blocked.
    3. **Heap growth: diff two heap profiles.** Take two profiles minutes
       apart from `net/http/pprof` and compare with `go tool pprof
       -base old.pb.gz new.pb.gz`, using `inuse_space`. What grew is what
       leaks.
    4. **The usual suspects.** Unbounded caches and maps (and maps never
       shrink), small subslices pinning big buffers, per-request goroutines
       blocked forever holding their stacks and everything they reference,
       timers and tickers never stopped in older Go code.
    5. **Then the latency.** Correlate spikes with GC: `gctrace`, the GC
       pause and CPU metrics in `runtime/metrics`, and mark assist time in
       CPU profiles (`runtime.gcAssistAlloc`). Spikes every few minutes
       while the heap grows usually mean GC work rising with the live
       heap. Reduce churn: an `alloc_space` profile shows who allocates
       most.
    6. **Check the knobs against the container.** `GOGC`, `GOMEMLIMIT`
       versus the memory limit (a live heap near `GOMEMLIMIT` means the GC
       runs constantly), and `GOMAXPROCS` versus the CPU limit (Day 14).
    7. **One slow request in detail.** `runtime/trace`, or the flight
       recorder (Go 1.25) to keep the last few seconds of trace in memory
       and dump them when a request is slow.
    8. **Fix and verify.** A benchmark with `-benchmem` and benchstat
       before and after, then the same production metrics, to confirm the
       growth and the spikes are gone.

    **Follow-ups to expect.**

    - *"Isn't it just stop-the-world pauses?"* Rarely. Go's STW phases are
      typically well under a millisecond. GC hurts tail latency through
      mark assists and CPU stolen from requests while marking runs.
    - *"What does `GOMEMLIMIT` do under memory pressure?"* The GC runs more
      often as memory approaches the limit. If the live heap is near it,
      the runtime caps GC CPU, so the service slows down instead of
      stalling, and it can still be OOM-killed if the live heap really
      exceeds the limit.
    - *"Would `sync.Pool` help?"* For short-lived, same-sized objects you
      get back, such as buffers. Not for objects whose ownership leaves
      the function, and not as a cache: it's emptied across GC cycles.
    - *"How is this different from C++?"* There's no `delete` to forget,
      but references you forget to drop leak exactly the same way.

    **C++ comparison worth saying.** It's the jemalloc or tcmalloc heap
    profiler and heaptrack workflow: snapshot, diff, find the growing
    allocation site. The differences are that Go's profiler is built in
    and safe in production, and fragmentation behaves differently: Go's
    allocator uses size classes and never moves objects.

    **Where it comes up.** Production and profiling rounds, and the war
    stories part of senior interviews (Day 14 has three). Low-latency
    teams care most: JioHotstar is the clearest case on your
    [company list](../interview/companies.md).

---

## Wrap-up

**Interview checklist items started today:** escape analysis and GC pacing
(reading `-gcflags=-m`, `GOGC` and `GOMEMLIMIT`), and capturing and reading
pprof profiles (heap and CPU, `-sample_index`, the flame graph, and the
`-base` diff from the drill). See the
[interview checklist](../interview/index.md).

**Further reading** (all free and official):

- [A guide to the Go garbage collector](https://go.dev/doc/gc-guide), the
  one to read in full
- [Diagnostics](https://go.dev/doc/diagnostics): profiling, tracing,
  debugging and runtime statistics
- [The Green Tea garbage collector](https://go.dev/blog/greenteagc)
- [Allocating on the stack](https://go.dev/blog/allocation-optimizations),
  the Go 1.25 and 1.26 slice optimizations
- [From unique to cleanups and weak](https://go.dev/blog/cleanups-and-weak)
- [Profiling Go programs](https://go.dev/blog/pprof), old but still the
  best walk through a pprof session
- [`runtime/pprof` package docs](https://pkg.go.dev/runtime/pprof) and
  [`benchstat` docs](https://pkg.go.dev/golang.org/x/perf/cmd/benchstat)

**New rows for the [C++ → Go reference](../reference/index.md):** `new` and
`delete`, stack objects → escape analysis; destructors and RAII →
`defer`/`Close` (with `AddCleanup` as a safety net); `std::weak_ptr` →
`weak.Pointer`; exceptions → `panic`/`recover`, for bugs only;
perf and heaptrack → pprof; comparing Google Benchmark runs → benchstat.
