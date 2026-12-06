# Day 1 · Modules, values and errors

Today you set up `payd` and write its first package, `money`: amounts as
integer minor units, arithmetic that refuses to overflow silently, and a
parser that a fuzzer can't break. Along the way you meet the three things a
C++ engineer has to unlearn first: headers, uninitialized state and
exceptions.

| | Session | What you do |
|---|---|---|
| S1 | [Concepts](#s1-concepts) | Packages and modules, zero values, methods, errors as values |
| S2 | [Internals and gotchas](#s2-internals-and-gotchas) | The toolchain pin, integer overflow, wrapping and matching errors |
| S3 | [Build: currencies and errors](#s3-currencies-and-errors) | `Currency`, `LookupCurrency`, the error types |
| S4 | [Build: amounts](#s4-amounts) | `Amount`, `String`, overflow-checked `Add`/`Sub`/`Neg` |
| S5 | [Build: parsing and fuzzing](#s5-parsing-and-fuzzing) | `Parse`, then a 30-second fuzz run |
| S6 | [Drill](#s6-drill) | Designing error types for a library, out loud |

**By the end of today** `go test -race ./...` is green in your repo, the
fuzzer finds nothing in 30 seconds, and you can explain when Go code uses a
sentinel error, a typed error, or plain wrapping.

| C++ you know | Go you'll use today |
|---|---|
| Translation units, headers, CMake targets | Packages (one directory), modules (`go.mod`), no headers |
| `public:` / `private:` | Capitalized names are exported, lowercase ones aren't |
| Constructors, default member initializers | Zero values, plus `NewX` functions by convention |
| `const` member functions | Value receivers (the method gets a copy) |
| Exceptions, `std::expected` | `(T, error)` results, `errors.Is`, `errors.AsType` |
| Signed overflow is UB | Signed overflow wraps, and is defined |

---

## S1 · Concepts {#s1-concepts}

20 minutes. Read, and run the snippets that look surprising.

### Packages replace headers and translation units

A Go **package** is a directory of `.go` files that all start with the same
`package` clause. They're compiled together as one unit, so there's nothing
like a header: every file in a package sees every other file's declarations.
A **module** is a tree of packages with a `go.mod` at its root; the module
path (`github.com/you/payd`) is the prefix of every import path inside it.

=== "C++"

    ```cpp
    // include/payd/money/amount.h
    #pragma once
    #include <cstdint>
    namespace payd::money {
    class Amount {
     public:
      Amount(std::int64_t minor, Currency c);
      std::int64_t minor() const;
     private:
      std::int64_t minor_;
      Currency currency_;
    };
    }  // namespace payd::money

    // src/money/amount.cpp
    #include "payd/money/amount.h"
    // ... plus a CMake target, include directories, and the link step.
    ```

=== "Go"

    ```go
    // internal/money/amount.go
    package money

    // Exported: starts with a capital letter.
    type Amount struct {
        minor    int64    // unexported: only code in package money sees it
        currency Currency
    }

    func New(minor int64, c Currency) Amount { return Amount{minor: minor, currency: c} }

    func (a Amount) Minor() int64 { return a.minor }
    ```

Your repo after today:

```text
payd/
├── go.mod                    module github.com/you/payd
├── .golangci.yml
└── internal/
    └── money/                package money (import "github.com/you/payd/internal/money")
        ├── doc.go
        ├── currency.go
        ├── errors.go
        ├── amount.go
        └── *_test.go         the tests you sync from the course
```

Visibility has exactly two levels, decided by the first letter of the name:
`Amount` is exported, `minor` isn't. There's no `protected`, no `friend`, and
no per-class access: unexported means "package-private". The `internal/`
directory adds one more rule enforced by the `go` command: packages under
`payd/internal/` can only be imported by code inside `payd/`. That's the Go
equivalent of headers you don't install.

### Every type has a zero value

Go never hands you uninitialized memory. A declared variable, a new struct
field, a fresh map entry or slice element all start at the type's **zero
value**: `0`, `""`, `false`, `nil` for pointers, slices, maps, channels,
functions and interfaces, and field-by-field zero for structs.

=== "C++"

    ```cpp
    struct Account {
      std::int64_t balance;   // indeterminate unless initialized
      std::string name;       // default-constructed: ""
    };
    Account a;               // reading a.balance is UB
    Account b{};             // value-initialized: balance == 0
    ```

=== "Go"

    ```go
    type Account struct {
        Balance int64
        Name    string
    }

    var a Account        // a.Balance == 0, a.Name == ""
    b := Account{}       // the same thing
    c := &Account{}      // pointer to a zero Account (escape analysis decides heap or stack)
    ```

There are no constructors. The convention is a `NewX` function when
construction needs work or validation, and **making the zero value useful**
whenever you can: `var b strings.Builder` and `var mu sync.Mutex` are ready to
use as declared. Today's `Amount{}` and `Currency{}` are deliberately valid
"nothing" values with `IsZero` methods.

### Methods, and value vs pointer receivers

A method is a function with a **receiver**. A value receiver gets a copy, a
pointer receiver can mutate the original:

```go
func (a Amount) Add(b Amount) (Amount, error) // like a const member function, on a copy
func (l *Ledger) Post(e Entry) error          // mutates the Ledger (Day 2)
```

`Amount` is two words, immutable and compared with `==`, so value receivers
are right: pass it and return it by value, like a small C++ value type.
There's no overloading, no default arguments, no operator overloading (you
write `a.Add(b)`, not `a + b`), and **no implicit conversions** at all, not
even `int32` to `int64`.

### Errors are values

A function that can fail returns an `error` as its last result, and the
caller checks it right there. `error` is a one-method interface:

```go
type error interface{ Error() string }
```

=== "C++"

    ```cpp
    std::expected<Amount, MoneyError> parse(std::string_view s);

    auto a = parse("USD 10.50");
    if (!a) return std::unexpected(a.error());   // propagate
    use(*a);
    ```

=== "Go"

    ```go
    func Parse(s string) (Amount, error)

    a, err := money.Parse("USD 10.50")
    if err != nil {
        return fmt.Errorf("reading invoice total: %w", err) // propagate, adding context
    }
    use(a)
    ```

Three ways to make errors you can inspect, which today's package uses all of:

1. **Sentinels**, package-level values compared with `errors.Is`:
   `var ErrOverflow = errors.New("money: amount overflows int64 minor units")`.
2. **Typed errors**, structs carrying details, extracted with
   `errors.AsType[*MismatchError](err)` (new in Go 1.26).
3. **Wrapping** with `fmt.Errorf("...: %w", err)`, which adds context and
   keeps the original reachable for `errors.Is` and `errors.AsType`.

`panic` exists, but it's for bugs (an impossible state, a violated
invariant), not for "the input was bad". Day 4 covers `defer`, `panic` and
`recover` properly.

---

## S2 · Internals and gotchas {#s2-internals-and-gotchas}

20 minutes.

### The toolchain pin

`go.mod` carries two versions:

```text title="go.mod"
module github.com/you/payd

go 1.26.0           // language version: newer syntax and std symbols are rejected

toolchain go1.26.11 // the release to build with
```

!!! warning "C++ instinct"
    `go mod init` on Go 1.26 writes `go 1.25.0`, one release **behind** the
    toolchain, so new modules build on every supported Go. With that line,
    `errors.AsType` (added in 1.26) fails to compile. Raise it once:
    `go get go@1.26.0 toolchain@go1.26.11`.

The course `Makefile` and Setup also pin `GOTOOLCHAIN=go1.26.11`. Without it,
the default `GOTOOLCHAIN=auto` lets `go` download and switch to a newer
toolchain when a dependency's `go.mod` asks for one. Convenient, and exactly
how "we're on 1.26" quietly becomes "we're on 1.27".

### Signed overflow is defined, and wraps

<div class="illo" data-illo="int-wrap"></div>

Go integers wrap like an odometer. Step past the largest value and you land on
the smallest, with no panic and no undefined behavior. For money that silent
wrap is the worst failure there is, so `money.Add` checks before it adds.

??? info "What's happening"
    In C++, signed overflow is undefined behavior, and the optimizer is allowed to
    assume it never happens. Go's spec defines it: signed arithmetic wraps in
    two's complement, and **never panics**.

    ```go
    x := int64(math.MaxInt64)
    x++                         // x == math.MinInt64. No trap, no UB, no warning.
    ```

    That's why `money.Add` checks before it adds. For money, a silent wrap from a
    huge credit to a huge debit is the worst possible failure. The checks are the
    classic ones:

    ```go
    // a + b overflows iff
    (b > 0 && a > math.MaxInt64-b) || (b < 0 && a < math.MinInt64-b)
    ```

    and `-math.MinInt64 == math.MinInt64`, so `Neg` needs its own check. `String`
    and `Parse` work with the magnitude in `uint64` to handle that one value.

!!! warning "C++ instinct"
    Constants are different: `const big = 1 << 62 * 4` is a compile error if
    you assign it to an `int64`, because untyped constants are exact and
    checked at compile time. Only **run-time** arithmetic wraps.

!!! example "Try it: zero values and wrapping overflow"
    No constructor runs, yet every field is usable; and `MaxInt64 + 1`
    wraps instead of trapping. Press **Run**, or **Edit** to change it
    first.

    ```go title="examples/tryit/day01-overflow/main.go"
    --8<-- "examples/tryit/day01-overflow/main.go"
    ```

### Matching errors

<div class="illo" data-illo="error-wrap"></div>

Wrapping with `%w` puts the original error inside a new envelope. `errors.Is`
and `errors.AsType` open the envelopes one by one to find it; `==` only sees
the outermost one, and `%v` throws the original away.

??? info "What's happening"
    ```go
    errors.Is(err, money.ErrOverflow)                  // walks the wrap chain, compares with ==
    mm, ok := errors.AsType[*money.MismatchError](err) // walks the chain, type-asserts
    ```

    - Compare errors with `errors.Is`, not `==`, as soon as anyone might wrap
      them. `err == ErrOverflow` breaks the moment a caller adds context.
    - Wrap with `%w` to keep the cause inspectable, `%v` to deliberately hide it
      (for example, not leaking a driver's error type through your API).
    - A typed error can also answer `errors.Is` for a sentinel by defining
      `Is(target error) bool`. Today's `*MismatchError` does that for
      `ErrCurrencyMismatch`, so callers can pick the level of detail they need.
    - Before Go 1.26 you'd write `var mm *MismatchError; errors.As(err, &mm)`.
      `errors.AsType` is generic, type-safe, and doesn't need the out-parameter.

!!! warning "C++ instinct"
    Don't match on `err.Error()` strings. The message is for humans and can
    change; `errors.Is` and `errors.AsType` are the contract.

!!! info "Internals"
    An `error` is an interface value: two words, a type pointer and a data
    pointer. That's why returning a nil `*MismatchError` as an `error` gives
    you a **non-nil** error, the most famous Go bug. Day 3 takes it apart;
    for today, always `return nil` literally on success.

!!! example "Try it: sentinels, typed errors and %w"
    All three kinds of inspectable error, matched through a wrap. Press
    **Run**, or **Edit** to change it first.

    ```go title="examples/tryit/day01-errors/main.go"
    --8<-- "examples/tryit/day01-errors/main.go"
    ```

### The tools you'll run all course

| Command | C++ equivalent | What it does |
|---|---|---|
| `gofmt -w .` (or your editor on save) | clang-format | The one format. Not a style choice in Go. |
| `go vet ./...` | `-Wall` plus some clang-tidy | Suspicious code: printf mismatches, copied locks, unreachable code |
| `golangci-lint run` | clang-tidy | vet plus staticcheck and the linters in `.golangci.yml` |
| `go test -race ./...` | ctest with TSan | Unit tests with the race detector (Day 5) |
| `go doc ./internal/money` | reading the header | Docs straight from comments |
| `go fix ./...` | clang-tidy `modernize-*` | New in 1.26: rewrites code to current idioms |

Doc comments are plain comments directly above a declaration, starting with
its name: `// Parse reads "CODE value"...`. golangci-lint and `go doc` both
rely on that shape.

---

## S3–S5 · Build {#s3-s5-build}

About 60 minutes: one session per step below.

### Start

```sh
cd ~/code/payd
cp "$COURSE/.golangci.yml" .
"$COURSE/scripts/sync-tests.sh" 01 .
go test ./...    # fails to build: no package code yet. That's the starting line.
```

The tests are in `package money_test`, an **external test package**: they
see only what you export, exactly like a user of your package. That's the
spec. You're free to name unexported things however you like.

### The API to implement

Package `internal/money`:

```go
// Currencies (values of an unexported-field struct, so callers can't forge one)
type Currency struct{ /* code string; exponent int */ }

var JPY, INR, SAR, AED, USD Currency // exponents 0, 2, 2, 2, 2

func LookupCurrency(code string) (Currency, error) // "USD" -> USD; else ErrUnknownCurrency
func (c Currency) Code() string                    // "USD"
func (c Currency) Exponent() int                   // 2
func (c Currency) IsZero() bool
func (c Currency) String() string                  // "USD"

// Amounts
type Amount struct{ /* minor int64; currency Currency */ }

func New(minor int64, c Currency) Amount
func (a Amount) Minor() int64
func (a Amount) Currency() Currency
func (a Amount) IsZero() bool                       // minor == 0
func (a Amount) Add(b Amount) (Amount, error)       // *MismatchError, or ErrOverflow
func (a Amount) Sub(b Amount) (Amount, error)
func (a Amount) Neg() (Amount, error)               // ErrOverflow for MinInt64
func (a Amount) String() string                     // "USD 10.50", "JPY 10000", "USD -0.05"
func Parse(s string) (Amount, error)                // inverse of String; errors are *ParseError

// Errors
var ErrOverflow, ErrCurrencyMismatch, ErrUnknownCurrency, ErrSyntax error

type MismatchError struct{ Op string; Left, Right Currency } // Op is "Add" or "Sub"
func (e *MismatchError) Error() string
func (e *MismatchError) Is(target error) bool // true for ErrCurrencyMismatch

type ParseError struct{ Input string; Err error } // Err is one of the sentinels
func (e *ParseError) Error() string
func (e *ParseError) Unwrap() error
```

Rules the tests check:

- On any error, the returned `Amount` is the zero `Amount`.
- `Parse` accepts exactly `"CODE value"`: one space, an upper-case supported
  code, an optional `-`, digits, and for two-decimal currencies an optional
  `.` with 1–2 digits (`"USD 10.5"` is 1050 cents). JPY takes no decimals.
  No `+`, no spaces, no thousands separators, no exponents, no `".50"` or
  `"10."`.
- Anything `Parse` accepts must survive `Parse(a.String())` unchanged.
- The full int64 range works, including `"SAR -92233720368547758.08"`.

### S3 · Currencies and errors {#s3-currencies-and-errors}

Write `doc.go` (the package comment), `currency.go` and `errors.go`. Run
`go test -run 'Currency' ./internal/money`. The other tests won't compile
until `Amount` exists, so stub `Amount` and its methods first if you want
early feedback: return zero values and a `nil` error.

### S4 · Amounts {#s4-amounts}

`New`, the accessors, `String`, then `Add`, `Sub` and `Neg` with the overflow
checks from S2. `go test -run 'Amount|Add|Sub|Neg|Overflow|Mismatch' ./internal/money`.

### S5 · Parsing and fuzzing {#s5-parsing-and-fuzzing}

Write `Parse`, run the whole suite with the race detector, then fuzz:

```sh
go test -race ./...
go test -run='^$' -fuzz=FuzzParse -fuzztime=30s ./internal/money
golangci-lint run
```

If the fuzzer finds a failure, it saves the input under
`internal/money/testdata/fuzz/FuzzParse/` and that file becomes a regular test
case from then on. Fix the bug, keep the file. That's Go's built-in
equivalent of a libFuzzer corpus with regression replay.

**Stretch.** Add `func (a Amount) Split(n int) ([]Amount, error)`, which
divides an amount into `n` parts that differ by at most one minor unit and
sum exactly to `a` (¥100 into 3 is 34, 33, 33). There are no course tests
for it: write your own table-driven test first.

??? example "Today's tests"

    === "amount_test.go"

        ```go
        --8<-- "solutions/day01/internal/money/amount_test.go"
        ```

    === "parse_test.go"

        ```go
        --8<-- "solutions/day01/internal/money/parse_test.go"
        ```

    === "currency_test.go"

        ```go
        --8<-- "solutions/day01/internal/money/currency_test.go"
        ```

??? tip "Hint 1: the shape of Currency"
    A struct with unexported fields, compared by value, is the simplest
    "closed enum with data" in Go. Package-level `var`s give you the five
    values; a `map[string]Currency` gives you `LookupCurrency`. `IsZero` is
    `c == Currency{}`.

??? tip "Hint 2: making the sentinel match a typed error"
    `errors.Is(err, target)` walks the chain and, at each error, first tries
    `==`, then calls the error's own `Is(target) bool` method if it has one.
    So `func (e *MismatchError) Is(t error) bool { return t == ErrCurrencyMismatch }`
    is all it takes.

??? tip "Hint 3: formatting the minor units"
    Format the magnitude with `strconv.FormatUint`, left-pad with zeros to at
    least `exponent+1` digits, and insert the `.` `exponent` digits from the
    right. Take the magnitude as `uint64(a.minor)` and negate it **as a
    uint64** when the amount is negative: that's the one way to get
    9223372036854775808 out of `math.MinInt64`.

??? tip "Hint 4: parsing without floats"
    `strings.Cut(s, " ")` splits code from value, then `strings.Cut(value, ".")`
    splits whole from fraction. Validate both parts as ASCII digits yourself
    (`strconv` accepts a leading `+`), pad the fraction to the exponent, and
    parse `whole+fraction` with `strconv.ParseUint`. A range error from
    `ParseUint` means `ErrOverflow`. Wrap whatever went wrong in a
    `*ParseError` in one place, in the exported `Parse`.

??? success "Reference solution"

    === "amount.go"

        ```go
        --8<-- "solutions/day01/internal/money/amount.go"
        ```

    === "currency.go"

        ```go
        --8<-- "solutions/day01/internal/money/currency.go"
        ```

    === "errors.go"

        ```go
        --8<-- "solutions/day01/internal/money/errors.go"
        ```

    === "doc.go"

        ```go
        --8<-- "solutions/day01/internal/money/doc.go"
        ```

Commit when it's green:

```sh
git add -A && git commit -m "Day 1: money package"
```

---

## S6 · Drill {#s6-drill}

20 minutes. Set the timer, answer out loud as if to an interviewer (aim
for 3–4 minutes), then open the model answer and compare.

> You're designing the error handling for a payments library that other
> teams will call. When do you use a sentinel error, a typed error, or plain
> wrapping? How does an HTTP handler three layers up turn those into status
> codes, and what goes wrong if you get it wrong?

??? note "Model answer"
    **What's being tested.** Whether you treat errors as part of a package's
    API, know the standard tools (`errors.Is`, `errors.As`/`AsType`, `%w`),
    and can keep error handling consistent across layers.

    **Senior-level outline.**

    1. **Errors are API.** Every exported sentinel or error type is a
       compatibility promise, like an exception class in a C++ library's
       public header. Export only what callers need to branch on.
    2. **Sentinels for categories callers branch on**: `ErrOverflow`,
       `ErrNotFound`, `io.EOF`, `sql.ErrNoRows`. Cheap, comparable, match with
       `errors.Is`.
    3. **Typed errors when the caller needs data**: which currencies
       mismatched, which field failed validation, a retry-after duration.
       Extract with `errors.AsType`. Give the type an `Is` method if it also
       belongs to a sentinel category, so callers can choose the level of
       detail.
    4. **Wrap with `%w` at each layer to add context** ("capturing payment
       pay_123: ledger post: money: overflow"). Use `%v` on purpose when you
       don't want to expose an implementation detail, such as a database
       driver's error types leaking into your public API.
    5. **Translate at the edge, once.** The HTTP handler maps with a switch
       over `errors.Is` / `errors.AsType`: not found to 404, validation to 400,
       mismatch to 422, an unknown error to 500 with a generic body. Log the
       full chain once, there, with a request ID, not at every layer.
    6. **Panics are for bugs**, not for bad input. A library that panics on
       bad input forces every caller to `recover`.

    **Follow-ups to expect.**

    - *"Why not compare `err.Error()` strings?"* Messages change, wrapping
      changes them, and it's not a contract.
    - *"What's the cost compared with exceptions?"* An error is an ordinary
      return value: no unwinding, no tables, but a branch at every call site.
      `fmt.Errorf` allocates, so hot paths use sentinels.
    - *"How do you return several errors?"* `errors.Join`; `errors.Is` checks
      each one.
    - *"What's the typed-nil bug?"* Returning a nil `*MyError` through an
      `error` interface gives a non-nil error. Day 3.

    **C++ comparison worth saying.** Sentinels are like `std::errc` codes,
    typed errors like an exception hierarchy you `dynamic_cast` into, and
    wrapping like `std::throw_with_nested`. The difference is that Go makes
    every failure point visible at the call site.

    **Where it comes up.** Take-home and online coding tests (Mujin's
    take-home, HENNGE's coding challenge) get read for error handling first; fintech teams (PayPay, Money Forward) probe how errors
    reach the API and the logs.

---

## Wrap-up

**Interview checklist items started today:** idiomatic structs and methods,
table-driven tests, fuzzing. See the [interview checklist](../interview/index.md).

**Further reading** (all free and official):

- [The Go spec on arithmetic operators and integer overflow](https://go.dev/ref/spec#Integer_overflow)
- [Effective Go: errors](https://go.dev/doc/effective_go#errors)
- [Working with errors in Go 1.13](https://go.dev/blog/go1.13-errors), which introduced `%w`, `errors.Is` and `errors.As`
- [`errors` package docs](https://pkg.go.dev/errors), including `AsType`
- [`go.mod` reference](https://go.dev/doc/modules/gomod-ref) and [Go toolchains](https://go.dev/doc/toolchain)
- [Go fuzzing](https://go.dev/doc/security/fuzz/)

**New rows for the [C++ → Go reference](../reference/index.md):** headers →
packages; `public`/`private` → capitalization; constructors → zero values
and `NewX`; `const` member functions → value receivers; exceptions and
`std::expected` → `(T, error)`; signed-overflow UB → defined wraparound.

