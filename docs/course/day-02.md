# Day 2 · Slices, maps and iterators

Today `payd` gets its core: package `ledger`, an in-memory double-entry
ledger where every entry's postings sum to zero and an account's balance is
the sum of its postings. Building it exercises the three data structures you
use in every Go program (slices, maps and strings) and the iterator protocol
added in Go 1.23. The C++ to unlearn: a slice is not a `std::vector`, and
passing one around shares memory in ways a vector never does.

| | Session | What you do |
|---|---|---|
| S1 | [Concepts](#s1-concepts) | Slices and arrays, `append`, maps, strings, iterators, `iota` |
| S2 | [Internals and gotchas](#s2-internals-and-gotchas) | Aliasing through spare capacity, `range` copies, map and string traps, `b.Loop` |
| S3 | [Build: accounts](#s3-accounts) | The types, `CreateAccount`, `Account`, `Balance` |
| S4 | [Build: posting](#s4-posting) | `Post` with validation, all-or-nothing |
| S5 | [Build: history and benchmarks](#s5-history-and-benchmarks) | The `History` iterator, `WithPostings`, three benchmarks |
| S6 | [Drill](#s6-drill) | What happens when a callee appends to your slice |

**By the end of today** `go test -race ./...` is green with the ledger
tests, you have benchmark numbers for `Post`, and you can draw a slice
header and say exactly when `append` shares memory with the caller.

| C++ you know | Go you'll use today |
|---|---|
| `std::vector<T>`, `std::span<T>` | Slices `[]T`: a pointer, a length and a capacity |
| `std::array<T, N>` | Arrays `[N]T`, which are values |
| `std::unordered_map`, `absl::flat_hash_map` | `map[K]V`, Swiss tables since Go 1.24 |
| `std::string`, `std::string_view` | `string` (immutable bytes) and `[]byte` |
| C++20 ranges, C++23 `std::generator` | `iter.Seq[V]` and range over functions |
| `enum class` | A defined type plus `iota` constants |
| Google Benchmark | `testing.B` with `b.Loop` |

---

## S1 · Concepts {#s1-concepts}

20 minutes. Read, and run the snippets that look surprising.

### A slice is a span that can grow

<div class="illo" data-illo="slice-window"></div>

A slice is a window over a shelf. The shelf is the **backing array**, and the
window's tag is the slice **header**: a pointer, a length and a capacity, 24
bytes. Assigning or passing a slice copies the tag, never the boxes, so
`sub := ps[1:3]` is a second window over the same shelf.

??? info "What's happening"
    A slice value is a three-word **header**: a pointer into a backing array, a
    length and a capacity. That's 24 bytes on a 64-bit machine. Indexing is
    bounds-checked against the length; the capacity says how far `append` can
    grow the slice before it needs a new array.

    === "C++"

        ```cpp
        std::vector<Posting> ps;            // owns its elements
        ps.reserve(8);
        ps.push_back(p);                    // may reallocate: spans and iterators into ps dangle
        std::span<const Posting> view{ps};  // non-owning: pointer + size
        auto sub = view.subspan(1, 2);      // still non-owning
        ```

    === "Go"

        ```go
        ps := make([]Posting, 0, 8) // len 0, cap 8: like reserve(8)
        ps = append(ps, p)          // may reallocate; always use the result
        sub := ps[1:3]              // a new header over the same array, no copy
        ```

    Assignment and parameter passing copy the header, never the elements. Arrays
    are the opposite: `[3]int` is a value, like `std::array`, and assignment
    copies every element.

    ```go
    a := make([]int, 3, 8)
    b := a        // copies the header: same backing array
    b[0] = 42
    fmt.Println(a[0])             // 42
    fmt.Println(unsafe.Sizeof(a)) // 24

    arr := [3]int{1, 2, 3}
    arr2 := arr   // copies the array
    arr2[0] = 9
    fmt.Println(arr[0])           // 1
    ```

    So a slice is closer to "a `std::span` that knows how much room is left
    after it" than to a vector. There's no owner. The garbage collector keeps
    the backing array alive while any header points into it, which is why Go
    never dangles: two slices can share an array, or silently stop sharing it,
    but neither ever points at freed memory.

### `append` and growth

<div class="illo" data-illo="slice-append"></div>

Press **append**. While there's room behind the window, `append` writes into
the next box. When the shelf is full it builds a longer one, copies the boxes
across and returns a tag for the new shelf. That's why the result is always
assigned back: `s = append(s, x)`.

??? info "What's happening"
    `s = append(s, x)` has two cases. If `len(s) < cap(s)`, it writes `x` into
    the existing array and returns a header with a larger length. Otherwise it
    allocates a bigger array, copies, appends, and returns a header to the new
    array. You must use the result, which is why the idiom assigns it back.

    Growth is amortized doubling for small slices and a gentler factor for large
    ones. This loop prints the capacity each time it changes:

    ```go
    var s []int
    last := -1
    for i := range 2000 {
        s = append(s, i)
        if cap(s) != last {
            fmt.Print(cap(s), " ")
            last = cap(s)
        }
    }
    // Go 1.26.11 on arm64: 4 8 16 32 64 128 256 512 848 1280 1792 2560
    ```

    Three things show in that output. Up to 256 elements, capacity doubles.
    After that, the factor eases from 2 toward 1.25. And every new capacity is
    rounded up to one of the allocator's size classes (848, not the 832 the
    formula gives). The first capacity is 4 because Go 1.26 starts a slice that
    doesn't escape in a small stack buffer. All of this is an implementation
    detail: don't depend on exact capacities. Like `reserve`, `make([]T, 0, n)`
    skips the intermediate copies when you know the size.

    The zero value of a slice is `nil`: no array, length 0, capacity 0. It's a
    valid empty slice. `len`, `range` and `append` all work on it, so there's no
    need to `make` a slice just to append to it. A nil slice and an empty
    non-nil one (`[]Posting{}`) differ only in `s == nil` and in some encoders,
    such as `encoding/json`, which writes `null` for nil. Return nil for "no
    results" unless a caller needs the difference.

    The standard library has what `<algorithm>` and the copy idioms give you:
    `copy(dst, src)` (copies `min(len(dst), len(src))` elements and returns the
    count), `slices.Clone` (a new array with the same elements),
    `slices.Concat` (several slices into one new array), `slices.Grow`,
    `slices.Sort`, `slices.Index` and more in the
    [`slices`](https://pkg.go.dev/slices) package.

### Maps

`map[K]V` is a hash table. `K` must be **comparable** (`==` is defined):
strings, numbers, pointers, and structs or arrays of comparable fields, so
`money.Currency` works as a key. Slices, maps and functions don't.

=== "C++"

    ```cpp
    std::unordered_map<std::string, Account> accounts;
    auto it = accounts.find(id);
    if (it == accounts.end()) { /* not found */ }
    accounts[id];            // inserts a default-constructed Account
    auto dup = accounts;     // deep copy
    ```

=== "Go"

    ```go
    accounts := make(map[AccountID]*account)
    a, ok := accounts[id]  // comma-ok: ok is false and a is nil if absent
    if !ok { /* not found */ }
    _ = accounts["nope"]   // a missing key reads as the zero value; nothing is inserted
    alias := accounts      // the same map: a map value is a handle, not the table
    dup := maps.Clone(accounts)
    delete(accounts, id)
    ```

Two differences from C++ matter today. Reading a missing key never inserts.
And a map variable is a reference to the runtime's table, so passing it to a
function lets that function modify your map. A set is
`map[K]struct{}`; the empty struct takes no space. The ledger uses one for
entry IDs.

### Strings

A Go `string` is an immutable sequence of bytes: a pointer and a length, 16
bytes. Source code is UTF-8 and so, by convention, are strings, but nothing
enforces it. `len` counts bytes, `s[i]` is a byte, and `range` decodes UTF-8
and yields runes (code points) with their byte offsets.

=== "C++"

    ```cpp
    std::string s = "héllo";   // owning, mutable, 6 bytes of UTF-8
    std::string_view v = s;    // non-owning: dangles if s goes away
    s[0] = 'H';                // fine
    ```

=== "Go"

    ```go
    s := "héllo"
    fmt.Println(len(s)) // 6: bytes
    fmt.Println(s[1])   // 195: the first byte of é
    for i, r := range s {
        fmt.Print(i, ":", string(r), " ") // 0:h 1:é 3:l 4:l 5:o
    }
    sub := s[1:3]  // "é": shares memory with s, can't dangle
    b := []byte(s) // a mutable copy
    // s[0] = 'H'  // compile error: strings are immutable
    ```

Think of a Go string as a `string_view` that the GC keeps valid and nobody
can write through. `[]byte` is the mutable form; converting between the two
copies. Build strings with `strings.Builder` (Day 1's `Amount.String` does).

### Iterators: range over functions

Go 1.23 added range over function types. An iterator is a function that
takes a `yield` callback and calls it once per element:

```go
package iter

type Seq[V any] func(yield func(V) bool)
type Seq2[K, V any] func(yield func(K, V) bool)
```

=== "C++"

    ```cpp
    // C++23: a coroutine the loop pulls values from.
    std::generator<int> countdown(int n) {
      for (int i = n; i > 0; --i) co_yield i;
    }
    for (int v : countdown(5)) { if (v == 3) break; std::cout << v << ' '; }
    ```

=== "Go"

    ```go
    func Countdown(n int) iter.Seq[int] {
        return func(yield func(int) bool) {
            for i := n; i > 0; i-- {
                if !yield(i) { // the loop body broke out: stop
                    return
                }
            }
        }
    }

    for v := range Countdown(5) { // prints 5 4
        if v == 3 {
            break
        }
        fmt.Print(v, " ")
    }
    ```

This is **push** style. A C++ range or generator is pulled: the loop asks
for the next element. In Go the iterator owns the loop and pushes each
element into the loop body, which the compiler turns into the `yield`
function. When the body runs `break` or `return`, `yield` returns `false`,
and the iterator must stop. There's no coroutine frame, and the compiler can
often inline the whole thing. `iter.Pull` converts a `Seq` to a pull-style
`next`/`stop` pair when you need to walk two sequences in lockstep.

The `slices` and `maps` packages speak this protocol:

```go
m := map[string]int{"b": 2, "a": 1, "c": 3}
keys := slices.Sorted(maps.Keys(m)) // [a b c]: maps.Keys is an iter.Seq
all := slices.Collect(Countdown(3)) // [3 2 1]
back := slices.Backward(ps)         // iter.Seq2[int, Posting]: index and value, last first
```

Today's `History` returns an `iter.Seq[Posting]`, so callers can stop
early without the ledger building a slice for them.

!!! example "Try it: an iterator, runes and sorted keys"
    A hand-written `iter.Seq`, `range` over a UTF-8 string, and map keys
    in a stable order. Press **Run**, or **Edit** to change it first.

    ```go title="examples/tryit/day02-iterators/main.go"
    --8<-- "examples/tryit/day02-iterators/main.go"
    ```

### Typed constants and `iota`

Go has no `enum`. You define a type and a block of typed constants, and
`iota` numbers them:

=== "C++"

    ```cpp
    enum class AccountType : std::uint8_t { Asset = 1, Liability, Equity, Revenue, Expense };
    ```

=== "Go"

    ```go
    type AccountType uint8

    const (
        Asset AccountType = iota + 1 // 1: keeps the zero value invalid
        Liability                    // 2: the expression repeats with the next iota
        Equity
        Revenue
        Expense
    )

    var accountTypeNames = [...]string{Asset: "asset", Liability: "liability" /* ... */}
    ```

Unlike `enum class`, the set isn't closed: `AccountType(99)` compiles, so
validate at the boundary (`CreateAccount` does). Starting at `iota + 1`
makes a forgotten field detectable. A `String() string` method makes `%v`
print the name; `[...]string{Asset: "asset"}` is an array literal indexed by
the constants and sized by the compiler.

---

## S2 · Internals and gotchas {#s2-internals-and-gotchas}

20 minutes.

### Aliasing through spare capacity

<div class="illo" data-illo="slice-comic"></div>

<div class="illo" data-illo="slice-alias"></div>

`base` has two postings and room for six more. Each `withFee` call appends
into the same free box, so the second call overwrites what the first
returned. The fix gives `append` no room to share, `ps[:len(ps):len(ps)]`,
or makes the copy explicit with `slices.Concat`.

??? info "What's happening"
    This helper looks harmless. It's the classic slice bug in Go code review:

    ```go
    type Posting struct { // simplified for the example
        Account string
        Amount  int64
    }

    func withFee(ps []Posting, fee Posting) []Posting {
        return append(ps, fee) // BUG when cap(ps) > len(ps)
    }

    base := make([]Posting, 2, 8) // two postings, room for six more
    a := withFee(base, Posting{Account: "fees", Amount: -300})
    b := withFee(base, Posting{Account: "fees", Amount: -1})
    fmt.Println(a[2], b[2]) // {fees -1} {fees -1}
    ```

    Both calls found room at index 2 of `base`'s array and wrote there. `a` and
    `b` are two headers over the same memory, so building `b` overwrote `a`.
    `base` still has length 2 and looks untouched, which is what makes the bug
    hard to see. With `cap(base) == len(base)` both calls would have
    reallocated and the code would have worked, so the bug depends on how the
    caller happened to build its slice.

    Two fixes. A **full slice expression** `s[low:high:max]` sets the capacity
    of the result to `max-low`, so capping it at the length forces `append` to
    copy. Or make the copy explicit:

    ```go
    func withFee(ps []Posting, fee Posting) []Posting {
        return append(ps[:len(ps):len(ps)], fee) // cap == len: append must reallocate
    }

    func withFee2(ps []Posting, fee Posting) []Posting {
        return slices.Concat(ps, []Posting{fee}) // always a new array
    }
    ```

    Today's `WithPostings` uses `slices.Concat`, and `TestWithPostings` builds
    its base entry with `make([]Posting, 2, 8)` to catch the naive version.

    !!! info "Internals"
        `append` is a built-in the compiler expands inline. When the new length
        fits in the capacity, it's a store and a length update. When it doesn't,
        it calls `runtime.growslice`, which picks the new capacity, allocates,
        and copies. The old array isn't freed: anything still pointing at it
        keeps it alive, and it now diverges from the new one.

!!! warning "C++ instinct"
    Passing a `std::vector` by value copies it, so a callee's `push_back`
    can't touch your elements. Passing a Go slice copies only the header.
    The callee's `append` either writes into your array past your length or
    reallocates, and you can't tell which from the call site.

!!! example "Try it: two appends, one array"
    Both appends write into the same spare slot. Then watch the growth
    policy as `append` reallocates. Press **Run**, or **Edit** to change
    it first.

    ```go title="examples/tryit/day02-aliasing/main.go"
    --8<-- "examples/tryit/day02-aliasing/main.go"
    ```

### `range` copies the element

```go
for _, p := range e.Postings {
    p.EntryID = id // changes a copy; e.Postings is unchanged
}
for i := range e.Postings {
    e.Postings[i].EntryID = id // changes the element
}
```

It's `for (auto p : v)` with no `auto&` form. Index when you need to
modify, and remember that ranging over a slice of large structs copies each
one. Since Go 1.22 each iteration has its own loop variable, so closures
that capture it are safe.

!!! warning "C++ instinct"
    `std::vector` has `operator==`. Go slices don't: `a == b` on two slices
    is a compile error, and the only comparison allowed is with `nil`. Use
    `slices.Equal(a, b)`, as today's `TestHistory` does. Arrays are
    comparable when their elements are, so `[2]Status` works as a map key
    (Day 3's transition test uses one).

### Map traps

- **A nil map reads fine and panics on write.** `var m map[string]int`
  gives `m["x"] == 0` and `len(m) == 0`, but `m["x"] = 1` panics with
  `assignment to entry in nil map`. Create maps with `make` or a literal,
  in your `New` function.
- **Iteration order is random, deliberately.** The runtime picks a
  different starting point each time, so code that depends on order fails
  early. When order matters, sort the keys: `slices.Sorted(maps.Keys(m))`.
- **Map elements aren't addressable.** `m["a"].Balance = x` is a compile
  error (`cannot assign to struct field m["a"].Balance in map`) because
  the table moves entries as it grows. Store pointers, as the ledger's
  `map[AccountID]*account` does, or read, modify and write back.
- **Concurrent writes are fatal.** Two goroutines writing a map without a
  lock can end the process with `fatal error: concurrent map writes`. That's
  not a panic, and `recover` can't catch it. Today's ledger isn't safe for
  concurrent use; Day 5 adds the mutex and the race detector.
- **Maps never shrink.** Deleting entries frees slots for reuse but keeps
  the memory. To give it back, copy the survivors into a new map.

!!! info "Internals"
    Since Go 1.24, maps are Swiss tables, the design behind
    `absl::flat_hash_map`. Slots are grouped in eights, each group with 8
    control bytes holding the slot's state and 7 bits of the key's hash. A
    lookup compares the whole control word against the hash at once (SIMD
    on amd64, bit tricks elsewhere) and only touches keys whose bits match.
    Go splits a big map into several tables of at most 1024 slots that grow
    independently, so one insert never rehashes the whole map.

### Strings: bytes, runes and copies

- `s[i]` is a byte and `len(s)` is a byte count. Use `range` or the
  `unicode/utf8` package for characters. Invalid UTF-8 decodes as
  `U+FFFD`, one byte at a time.
- `string(rune(65))` is `"A"`, not `"65"`. Use `strconv.Itoa`. `go vet`
  flags `string(i)` on a plain integer.
- `[]byte(s)` and `string(b)` copy. The compiler skips the copy in a few
  places, such as a map lookup `m[string(b)]`.
- A substring shares the original's memory, so a short substring of a huge
  string keeps all of it alive. `strings.Clone` makes an independent copy.

### Benchmarks with `b.Loop`

```go
func BenchmarkPost(b *testing.B) {
    l := newLedger(b) // setup: not timed
    e := capture()
    for b.Loop() {    // Go 1.24: only this loop is timed
        if _, err := l.Post(e); err != nil {
            b.Fatal(err)
        }
    }
}
```

`b.Loop` runs the body as many times as the benchmark needs. Setup before
the loop and cleanup after it run once and aren't timed, so there's no
`b.ResetTimer`. The older `for range b.N` form runs the whole function
several times with growing `b.N`, setup included. `b.Loop` also keeps the
compiler from optimizing away calls in the body whose results you ignore,
the job `benchmark::DoNotOptimize` does in Google Benchmark.

```sh
go test -run '^$' -bench . -benchmem ./internal/ledger
```

`-run '^$'` skips the unit tests, and `-benchmem` adds `B/op` and
`allocs/op`. Without it you only see time.

!!! warning "C++ instinct"
    A Go benchmark measures the garbage collector too. An allocation costs
    something when it happens and again later, as GC work, and neither
    shows up as a `delete` you can point at. `allocs/op` is often the more
    stable number to track; Day 4 is about driving it down.

---

## S3–S5 · Build {#s3-s5-build}

About 60 minutes: one session per step below.

### Start

```sh
cd ~/code/payd
"$COURSE/scripts/sync-tests.sh" 02 .
go get github.com/google/uuid@v1.6.0
go test ./...    # fails to build: package ledger doesn't exist yet
```

If Day 1 isn't green, catch up first with
`"$COURSE/scripts/checkpoint.sh" 01 .`. It overwrites your files with the
Day 1 solution, so commit before you run it.

`github.com/google/uuid` is the one dependency today: `Post` gives every
entry a UUIDv7, which sorts by creation time. The tests are in package
`ledger_test` and import it to check the version.

### The API to implement

Package `internal/ledger`:

```go
type AccountID string // e.g. "merchant:m42:payable:JPY"

type AccountType uint8

const (
    Asset AccountType = iota + 1
    Liability
    Equity
    Revenue
    Expense
)

func (t AccountType) String() string // "asset", ..., "expense"; "AccountType(N)" otherwise

type Account struct {
    ID       AccountID
    Type     AccountType
    Currency money.Currency
}

type Posting struct {
    EntryID string       // set by Post
    Account AccountID
    Amount  money.Amount // positive: debit; negative: credit
}

type Entry struct {
    ID          string // Post assigns a UUIDv7 when empty
    Description string
    Postings    []Posting
    CreatedAt   time.Time // set by Post
}

var (
    ErrAccountExists, ErrAccountNotFound, ErrInvalidAccount error
    ErrEntryExists, ErrInvalidEntry, ErrUnbalanced         error
)

type Ledger struct{ /* unexported fields */ } // not safe for concurrent use

func New() *Ledger
func (l *Ledger) CreateAccount(a Account) error
func (l *Ledger) Account(id AccountID) (Account, error)
func (l *Ledger) Balance(id AccountID) (money.Amount, error)
func (l *Ledger) Post(e Entry) (Entry, error)          // returns the stored entry
func (l *Ledger) History(id AccountID) iter.Seq[Posting] // oldest first

func WithPostings(e Entry, extra ...Posting) Entry
```

Rules the tests check (every error is matched with `errors.Is`, so wrap
freely):

- `CreateAccount` returns `ErrInvalidAccount` for an empty ID, a type
  outside `Asset`..`Expense`, or a zero currency, and `ErrAccountExists`
  for a duplicate ID. A new account's balance is zero **in its currency**:
  `money.New(0, currency)`, not `money.Amount{}`.
- `Account` and `Balance` return `ErrAccountNotFound` for unknown IDs.
- `Post` rejects an entry with fewer than 2 postings, a zero posting, or a
  posting whose currency differs from its account's (`ErrInvalidEntry`);
  an unknown account (`ErrAccountNotFound`); postings that don't sum to
  zero **per currency** (`ErrUnbalanced`, even if the raw numbers cancel
  across currencies); and any sum or resulting balance that overflows (an
  error matching `money.ErrOverflow`).
- A rejected entry changes nothing, including when only the last posting's
  balance would overflow.
- `Post` keeps a caller-supplied ID and rejects a reused one with
  `ErrEntryExists`. With no ID it assigns a UUIDv7. It sets `CreatedAt`
  and the `EntryID` of every returned posting.
- No shared memory: changing the caller's `Postings` after `Post`, or the
  returned entry's `Postings`, must not change the ledger.
- `History` yields oldest first, stops when the loop breaks, and is empty
  for an unknown account.
- `WithPostings` never shares a backing array with `e.Postings`, even when
  it has spare capacity.

### S3 · Accounts {#s3-accounts}

Create `internal/ledger/ledger.go` with a package comment, the types and
the errors. The `Ledger` needs two maps: accounts by ID (store pointers, so
you can update a balance in place) and a set of entry IDs. Each account
keeps its `Account`, its balance and its postings. The reference embeds
`Account` in an unexported `account` struct; embedding is Day 3, and a
named field works just as well.

Write `New`, `String`, `CreateAccount`, `Account` and `Balance`, and stub
`Post`, `History` and `WithPostings` so the package compiles. A stub
`History` must return an empty function, `func(func(Posting) bool) {}`,
not `nil`: ranging over a nil function panics. Then:

```sh
go test -run 'AccountType|CreateAccount' ./internal/ledger
```

### S4 · Posting {#s4-posting}

`Post` in three phases: check, compute, apply. Validate the shape and the
per-currency sums, then compute every touched account's new balance
without changing anything, and only then assign the ID and timestamp and
apply. Copy the postings on the way in and on the way out.

```sh
go test -run 'Post' ./internal/ledger
```

`TestPostIsAllOrNothingOnBalanceOverflow` is the one that catches the
subtle bug: read it if it fails. `TestPostCopiesPostings` reads the ledger
through `History`, so it passes trivially against the stub and only proves
something after S5.

### S5 · History and benchmarks {#s5-history-and-benchmarks}

Write `History` as an `iter.Seq[Posting]` and `WithPostings` with
`slices.Concat`. Then run everything with the race detector, and the
benchmarks:

```sh
go test -race ./...
go test -run '^$' -bench . -benchmem ./internal/ledger
golangci-lint run
```

On the author's machine (Apple M4 Pro), the reference `BenchmarkPost` ran
at about 1476 ns/op with 4 allocs/op, and `BenchmarkHistory` made 0
allocations while iterating 1000 postings. Write your numbers down. Can you
name the four allocations in `Post`? Day 4 answers that with a profiler.

**Stretch.** Add `Balances() iter.Seq2[AccountID, money.Amount]`, which
yields every account's balance in sorted ID order, or `Entries()
iter.Seq2[int, Entry]`, which yields entries in posting order (you'll need
to keep them). There are no course tests: write your own, including one
that breaks out of the loop early.

??? example "Today's tests"

    === "ledger_test.go"

        ```go
        --8<-- "solutions/day02/internal/ledger/ledger_test.go"
        ```

??? tip "Hint 1: start every sum at zero in the right currency"
    The zero `money.Amount` has no currency, so
    `money.Amount{}.Add(jpy(5))` fails with a currency mismatch. Keep
    per-currency sums in a `map[money.Currency]money.Amount` (a `Currency`
    is a comparable struct, so it's a valid key) and seed a missing entry
    with `money.New(0, c)`. New account balances need the same treatment,
    because the tests compare them with `jpy(0)`.

??? tip "Hint 2: all-or-nothing"
    Compute before you apply. Build `next := map[AccountID]money.Amount{}`:
    for each posting, start from `next[id]` if present, else from the
    account's current balance, and `Add` the amount. Return on the first
    error. Only after the loop finishes do you write `next` back into the
    accounts, append the postings to their histories, and record the entry
    ID. Generate the UUID after validation, too.

??? tip "Hint 3: two copies"
    Setting `EntryID` on the caller's slice would write into the caller's
    memory, so `slices.Clone(e.Postings)` first and set the IDs on the
    clone. Appending a `Posting` to an account's history copies the struct.
    Return another `slices.Clone`, so the caller's later writes to the
    returned entry can't reach anything the ledger keeps. Day 4 gets this
    down to one copy.

??? tip "Hint 4: the iterator"
    ```go
    func (l *Ledger) History(id AccountID) iter.Seq[Posting] {
        return func(yield func(Posting) bool) {
            a, ok := l.accounts[id]
            if !ok {
                return // empty sequence
            }
            for _, p := range a.postings {
                if !yield(p) {
                    return
                }
            }
        }
    }
    ```
    Forgetting the `if !yield(p)` check isn't just inefficient. If the loop
    body has broken out, the next `yield` call panics with `range function
    continued iteration after function for loop body returned false`.

??? success "Reference solution"

    === "ledger.go"

        ```go
        --8<-- "solutions/day02/internal/ledger/ledger.go"
        ```

    === "go.mod"

        ```text
        --8<-- "solutions/day02/go.mod"
        ```

Commit when it's green:

```sh
git add -A && git commit -m "Day 2: in-memory ledger"
```

---

## S6 · Drill {#s6-drill}

20 minutes. Set the timer, answer out loud as if to an interviewer (aim
for 3–4 minutes), then open the model answer and compare.

> A function receives a slice from you and appends to it. What can happen
> to your data? How do you design APIs so it can't bite?

??? note "Model answer"
    **What's being tested.** Whether you know the slice header (pointer,
    length, capacity) well enough to predict sharing, and whether you think
    about ownership at API boundaries rather than relying on luck.

    **Senior-level outline.**

    1. **A slice is a header over a shared array.** Passing it copies the
       pointer, length and capacity, never the elements. What `append` does
       next depends on capacity.
    2. **Within capacity, the callee writes into your array.** The new
       element lands past your length, so you don't see it through your
       slice. But the memory is shared: if you append later, or the callee
       appends again from the same base, one write overwrites the other.
       Two results built from the same base silently alias.
    3. **Beyond capacity, `append` reallocates** and you're unaffected. The
       callee's result and your slice have diverged. That's why the bug is
       intermittent: it depends on how the caller built the slice.
    4. **Writes through the slice are always shared.** If the callee
       assigns `s[0] = x`, you see it, whatever the capacity.
    5. **Sub-slicing shares too.** `small := big[:10]` keeps the whole
       array alive, a memory leak if `big` was a 10 MB read buffer.
       `slices.Clone` what you keep.
    6. **Design rules.** Follow `append`'s contract: return the result and
       let the caller assign it. Document who owns a slice after the call.
       Clone at API boundaries, in and out, as the ledger does with
       `Post`. When you hand out a sub-slice, cap it with `s[a:b:b]` so an
       `append` on it must reallocate. Prefer `slices.Concat` or
       `slices.Clone` over clever reuse unless a profile says otherwise.

    **Follow-ups to expect.**

    - *"How does capacity grow?"* Roughly doubling for small slices, then
      a gentler factor, rounded to allocator size classes. An
      implementation detail.
    - *"Isn't cloning everywhere slow?"* It's one allocation and a
      `memmove`. Clone at boundaries you don't control, and measure before
      removing a copy (Day 4 does exactly this).
    - *"What does `s[a:b:c]` do?"* Sets the result's capacity to `c-a`,
      limiting how far `append` can write in place.
    - *"Is a nil slice different from an empty one?"* Both have length 0
      and `append` works on both. They differ in `s == nil` and in some
      encoders: `encoding/json` writes `null` for nil.

    **C++ comparison worth saying.** It's like holding a `std::span` into
    a vector that someone else `push_back`s into. In C++ a reallocation
    leaves your span dangling. In Go the GC keeps the old array alive, so
    nothing dangles: you just share memory, or silently stop sharing it.

    **Where it comes up.** Live coding rounds (JioHotstar, Zensar and the
    IT-services screens on your [company list](../interview/companies.md))
    and code review of take-homes, where an aliasing `append` is the
    classic subtle bug.

---

## Wrap-up

**Interview checklist items started today:** slice internals (the header,
growth, aliasing and the fixes). See the
[interview checklist](../interview/index.md).

**Further reading** (all free and official):

- [Go slices: usage and internals](https://go.dev/blog/slices-intro)
- [Go maps in action](https://go.dev/blog/maps), older but accurate on
  semantics
- [Faster Go maps with Swiss Tables](https://go.dev/blog/swisstable), the
  Go 1.24 implementation
- [Range over function types](https://go.dev/blog/range-functions)
- [Strings, bytes, runes and characters in Go](https://go.dev/blog/strings)
- [More predictable benchmarking with `testing.B.Loop`](https://go.dev/blog/testing-b-loop)
- [`slices` package docs](https://pkg.go.dev/slices) and
  [`iter` package docs](https://pkg.go.dev/iter)

**New rows for the [C++ → Go reference](../reference/index.md):**
`std::vector`/`std::span` → slices; `std::unordered_map` → `map`;
`std::string`/`std::string_view` → `string` and `[]byte`; C++20 ranges →
`iter.Seq`; `enum class` → typed constants with `iota`; Google Benchmark →
`testing.B` with `b.Loop`.
