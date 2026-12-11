# Day 10 · Stack or heap

No new features today. You measure `Post` and find out where each of its
allocations comes from. Then you cut them from 8 to 3 per call, with a test
that keeps them there. Along the way you learn how Go decides between stack
and heap, and how its garbage collector paces itself. You also meet the Go
versions of destructors, weak pointers and exceptions. The C++ to unlearn:
you don't choose stack or heap in Go. The compiler does, and your job is to
check its decision.

| | Session | What you do |
|---|---|---|
| S1 | [Learn](#s1-learn) | Stack or heap: the compiler decides. Benchmark hygiene. Pinning allocations in a test |
| S2 | [Build](#s2-build) | Baseline |
| S3 | [Finish and explain](#s3-finish-and-explain) | Get today's tests green, then answer one question out loud |

**By the end of today** you have a measured baseline of the ledger's allocations, and you can read the compiler's escape analysis.

| C++ you know | Go you'll use today |
|---|---|
| `new`/`delete`, stack objects | Escape analysis picks stack or heap |
| Destructors, RAII | `defer` and `Close`. `runtime.AddCleanup` as a safety net |
| `std::weak_ptr` | `weak.Pointer[T]` |
| Exceptions | `panic` and `recover`, for bugs only |
| Object pools, free lists | `sync.Pool` |
| perf, heaptrack, jemalloc profiling | pprof CPU and heap profiles |
| Comparing Google Benchmark runs | `benchstat` |

---

## S1 · Learn {#s1-learn}

20 minutes. Read, and run the snippets that look surprising.

### Stack or heap: the compiler decides

<div class="illo" data-illo="escape"></div>

You don't choose the stack or the heap: the compiler does. A value stays in
its function's frame unless it might outlive the function. If it might, Go
allocates it on the heap, and the garbage collector frees it later. Ask with
`-gcflags=-m`.

??? info "What's happening"
    In C++ you choose. A local lives on the stack, and `new` puts it on the
    heap. Using a local's address after the function returns is undefined
    behavior. In Go, `&x`, `new(T)` and `make` don't decide anything. At
    compile time, **escape analysis** proves whether a value can outlive its
    stack frame. If it can't, the value stays on the stack, whatever syntax
    created it. If it might, the compiler moves it to the heap.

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
    something on the heap (a global, a map, a struct that escapes). Values
    converted to an interface when the callee might keep them, which includes
    every `fmt` argument. Variables captured by a closure that escapes. And
    slices that are too large, or whose size isn't known. That last rule keeps
    loosening. Go 1.25 gives small variable-size `make` calls a 32-byte stack
    buffer (hence `scratch` above), and Go 1.26 does the same at `append`
    sites. Check with `-m` rather than guessing.

    The vocabulary: `moved to heap: x` (a variable), `... escapes to heap` (an
    expression's allocation), `does not escape`, `leaking param: p` (the
    parameter flows somewhere: to a result, or to the heap), and `can inline`.

### Benchmark hygiene

- **Always pass `-benchmem`** (or call `b.ReportAllocs`). Without it you
  see time only, and allocations are usually what explains the time.
- **One run is an anecdote.** Run 6–10 times with `-count` and compare with
  `benchstat`, which reports the median, a 95% confidence interval and a
  p-value for the difference. Today uses `-count=8`.
- **Compare like with like.** Same machine, same power state, nothing heavy
  running alongside. The first runs after a build are often slower (cold
  caches). Many runs plus benchstat smooth that out.
- **Know what the benchmark's state does.** `BenchmarkPost` posts into one
  store for the whole run, so every posting and entry ID stays live and the
  heap grows. The GC's marking cost grows with it and lands in your
  numbers. That's fine for an A/B comparison. Just don't read the absolute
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
    A heap allocation goes through `runtime.mallocgc`. It rounds the size up
    to a size class, and takes a slot from the current P's cache (`mcache`,
    like tcmalloc's per-thread caches). Then it zeroes the slot, and
    sometimes pays for a mark assist. Then the GC marks the object in every
    cycle it survives and sweeps it once it's dead. A stack allocation is
    part of the frame: no call, and it's gone when the function returns.
    That's why cutting allocations often helps more than micro-optimizing
    code.

!!! example "Try it: count allocations"
    `testing.AllocsPerRun` on a few lines that look free and some that
    aren't. This one runs as `go test`. Press **Run**, or **Edit** to
    change it first.

    ```go title="examples/tryit/day04-allocs/main_test.go"
    --8<-- "examples/tryit/day04-allocs/main_test.go"
    ```

---

## S2 · Build {#s2-build}

20 minutes.

### Start

```sh
cd ~/code/payd
course sync 10 .
go test ./internal/ledger    # TestPostAllocationBudget fails: 8 allocations per call, budget is 3
mkdir -p bench
```

If Day 9 isn't green, catch up with `course checkpoint 09 .`
(commit first: it overwrites your files).

Seeing the budget test fail first matters: it proves the test measures
something before you rely on it to guard your change.

### The API to implement

No new API. The signatures are Day 7's. What changes is their cost:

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

### Baseline {#s3-baseline}

Record the before numbers. Eight runs of each benchmark take about 20
seconds:

```sh
go test -run '^$' -bench 'Post|Balance' -benchmem -count=8 ./internal/ledger > bench/before.txt
```

Ask the compiler what escapes:

```sh
go build -gcflags=-m ./internal/ledger 2>&1 | grep -E 'ledger.go|memstore.go'
```

The lines that matter, from the reference Day 7 code (your line numbers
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

Read them in order. Both `Totals` instances (one per GC shape, Day 7)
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
allocated, so the counts are scaled estimates. Read the proportions. Add
`-list 'ledger.Totals'` to see the lines: the `make` and the first
`out[k] = sum`, two allocations per call.

So the eight are: 2 for each `Totals` map, 2 `slices.Clone` copies, the
UUID string, and one inside `github.com/google/uuid`, where
`NewRandomFromReader` passes `uuid[:]` to an `io.Reader` interface. The
callee is unknown, so the 16-byte array escapes. That one is out of your
hands.

Profiling flags leave `mem.out` (and a `ledger.test` binary) in your
current directory. Don't commit them.

---

## S3 · Finish and explain {#s3-finish-and-explain}

20 minutes.

Finish today's build step until its tests pass. Then answer the question out loud, as you would to a colleague or an interviewer. Take three or four minutes, then open the model answer to compare.

> How does the Go compiler decide whether a variable lives on the stack or the heap, and how do you find out?

??? note "Model answer"
    1. **Escape analysis.** The compiler keeps a value on the stack when it can prove the value doesn't outlive the function. Otherwise it moves to the heap.
    2. **Common reasons to escape:**

        - returning a pointer to a local
        - storing it in an interface or a long-lived structure
        - capturing it in a closure that outlives the call
        - a size unknown at compile time.

    3. **Find out** with `go build -gcflags=-m`, and measure with benchmarks
       run with `-benchmem` or `testing.AllocsPerRun`.
    4. **Why it matters:** heap allocations cost GC work. Stack ones are
       nearly free. You can't choose directly, only write code the compiler
       can prove safe.

## Wrap-up

Next: [Day 11 · The garbage collector](day-11.md), which carries on from here.
