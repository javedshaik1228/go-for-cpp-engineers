# Day 9 · Generics

Today the payment entity comes together, and you use generics for the first time. Go's type parameters cover what templates were mostly used for, and deliberately nothing more.

| | Session | What you do |
|---|---|---|
| S1 | [Learn](#s1-learn) | Generics: type parameters and constraints. Generics aren't templates. Pointer or value receivers: pick one per type |
| S2 | [Build](#s2-build) | The payment entity |
| S3 | [Finish and explain](#s3-finish-and-explain) | Get today's tests green, then answer one question out loud |

**By the end of today** `go test -race ./...` is green, and everything
outside `ledger` can depend on `ledger.Store`. And you can draw an interface
value, and explain why a nil pointer returned as an `error` isn't `nil`.

---

## S1 · Learn {#s1-learn}

20 minutes. Read, and run the snippets that look surprising.

### Generics: type parameters and constraints

Functions and types can take type parameters. Today's generic function
groups and sums postings by any comparable key:

=== "C++"

    ```cpp
    template <class K, class KeyFn>  // compiled once per K and KeyFn
    std::unordered_map<K, Amount> totals(std::span<const Posting> ps, KeyFn key);
    ```

=== "Go"

    ```go
    func Totals[K comparable](ps []Posting, key func(Posting) K) (map[K]money.Amount, error)

    byCurrency, err := ledger.Totals(ps, func(p ledger.Posting) money.Currency { return p.Amount.Currency() })
    byAccount, err := ledger.Totals(ps, func(p ledger.Posting) ledger.AccountID { return p.Account })
    ```

`K` is inferred from the function argument. The constraint `comparable` is
what makes `K` usable as a map key. Constraints are interfaces read as
**type sets**:

```go
type Integer interface{ ~int64 | ~int32 } // types whose underlying type is int64 or int32

func Sum[T Integer](xs []T) T {
    var t T
    for _, x := range xs {
        t += x // allowed: every type in the set supports +
    }
    return t
}

type Cents int64

Sum([]Cents{4, 5}) // 9: Cents is in the set because of the ~
```

An interface with a union like `~int64 | ~int32` works only as a constraint,
never as the type of a variable. It describes a set of types to the
compiler, not a run-time value. `any` (an alias for `interface{}`) allows
every type, `comparable` allows the types `==` works on, and `cmp.Ordered`
is the standard constraint for `<`. Before Go 1.26, a generic type couldn't
refer to itself in its own type parameter list. Go 1.26 removed that rule,
so a constraint can now say "a type that adds to itself":

```go
type Adder[A Adder[A]] interface{ Add(A) A } // allowed since Go 1.26

func SumAll[A Adder[A]](xs ...A) A {
    var s A
    for _, x := range xs {
        s = s.Add(x)
    }
    return s
}
```

What's missing compared with templates: no specialization, no SFINAE or
overloading on constraints, no non-type parameters (`template <int N>`),
and no generic methods. A method can't declare its own type parameters in
Go 1.26, which is why `Totals` is a function that takes the postings, not a
method on `MemStore`. Generic types are fine: `type Set[T comparable]
struct{...}`, whose methods use the type's parameter.

### Generics aren't templates

!!! info "Internals"
    C++ instantiates a template separately for every type argument. Go
    compiles one instance per **GC shape**: roughly the underlying type,
    with all pointer types sharing a single shape. It passes a hidden
    dictionary with the type-specific details: type descriptors, method
    pointers, itabs. You can see it in this repo: `go build -gcflags=-m` and
    pprof both name the instances `Totals[go.shape.string]` (for
    `AccountID`, whose underlying type is `string`) and
    `Totals[go.shape.struct { ... }]` (for `money.Currency`). Builds stay
    fast and binaries small. The price is that calls to a type parameter's
    methods go through the dictionary, which can be slower than
    hand-specialized code and can block inlining.

So don't assume generics are free the way templates are. They're a good
fit for containers and algorithms over values (`slices`, `maps`,
`Totals`). For behavior, use an interface. When a generic function is hot,
benchmark it against a specialized version.

### Pointer or value receivers: pick one per type

If any method needs a pointer receiver (it mutates, or the struct is large
or holds a mutex), give every method a pointer receiver. Mixing them makes
the method sets of `T` and `*T` differ, so whether a value satisfies an
interface depends on whether you stored a `T` or a `*T`. In `payd`,
`money.Amount` uses values everywhere (small, immutable) and `Payment` uses
pointers everywhere (its methods change it, and `New` returns `*Payment`).

One `String` trap while you're writing them: don't call
`fmt.Sprintf("%v", s)` on the receiver inside its own `String` method.
`%v` calls `String` again, and the recursion never ends. Format the
underlying value instead, as `Status.String` does with
`strconv.Itoa(int(s))`.

!!! info "Internals"
    A call through an interface loads the method pointer from the itab and
    makes an indirect call. The branch is cheap when predicted. The larger
    costs are two. The compiler can't inline across it. And escape analysis
    must assume the unknown callee keeps its arguments, so values passed
    through interfaces tend to go to the heap (Day 10). An assertion to a
    concrete type, `v.(*T)`, is one compare of the type word. An assertion
    to an interface type needs an itab, looked up in a runtime table and
    cached. Profile-guided optimization (Go 1.21+) can devirtualize hot
    interface calls. Given a profile, the compiler adds a check for the
    concrete type it saw most, and a direct, inlinable call for it.

---

## S2 · Build {#s2-build}

20 minutes.

You synced the tests for this stretch on [Day 7](day-07.md#s2-build). If Day 8 isn't green yet, finish it first.

### The payment entity {#s5-the-payment-entity}

Create `internal/payment/payment.go`: `Timestamps` with an unexported
`touch(now)` method, `Payment` embedding it, `New`, the four simple moves,
`Capture` and `Refund`. A small `moveTo(to, now)` helper that calls
`Transition`, sets the status and touches the timestamp keeps the four
simple methods to one line each.

```sh
go test -race ./...
golangci-lint run
```

**Stretch.** Give `Status` `MarshalText` and `UnmarshalText` methods
(built on `String` and `ParseStatus`) so it encodes as `"captured"` in
JSON, and test the round trip through `encoding/json`. Or replace the
hand-written `String` with one generated by `stringer -linecomment`, run
through `go generate` as a module tool (`go get -tool`). Check that the
version it records builds with Go 1.26.

??? example "Today's tests"

    === "memstore_test.go"

        ```go
        --8<-- "solutions/day09/internal/ledger/memstore_test.go"
        ```

    === "status_test.go"

        ```go
        --8<-- "solutions/day09/internal/payment/status_test.go"
        ```

    === "payment_test.go"

        ```go
        --8<-- "solutions/day09/internal/payment/payment_test.go"
        ```

??? tip "Hint 1: let the compiler drive the refactor"
    After the renames, add the `var _ Store = (*MemStore)(nil)` line
    first. Every method with a missing `ctx` or a wrong result type shows
    up as one precise compile error. A parameter you don't use yet can be
    named `_`: `func (s *MemStore) Balance(_ context.Context, id AccountID)`.

??? tip "Hint 2: Totals"
    One map, one loop. For each posting, compute `k := key(p)`. If `k`
    isn't in the map yet, start from `money.New(0, p.Amount.Currency())`.
    Then `Add`. `money.Amount.Add` already returns a `*MismatchError`
    (which matches `ErrCurrencyMismatch`) for a mixed group and
    `ErrOverflow` on overflow, so return `nil, err` and let it through. In
    `Post`, `Totals(e.Postings, func(p Posting) AccountID { return p.Account })`
    gives each account's delta. Add it to the current balance into a
    `next` map before applying anything.

??? tip "Hint 3: the table and the typed nil"
    `map[Status][]Status` reads like the diagram, and `CanTransition` is a
    linear scan of `transitions[from]` (a missing key gives a nil slice,
    which is simply empty). `Transition` returns the literal `nil` on
    success and `&TransitionError{From: from, To: to}` otherwise. `Is` is
    one line: `return target == ErrInvalidTransition`.

??? tip "Hint 4: Capture and Refund"
    Check, check, then mutate. `Capture`: `Transition(p.Status,
    StatusCaptured)`, then the amount against `p.Amount`, then set
    `Captured` and move. `Refund`: compute
    `left, err := p.Captured.Sub(p.Refunded)`. The target is `StatusRefunded` if `amount == left`, else
    `StatusPartiallyRefunded`. Check that transition, then the amount
    against `left`, then add to `Refunded` and move. One `checkAmount(amount,
    limit)` helper covers the currency, sign and limit checks for both.

??? success "Reference solution"

    === "ledger.go"

        ```go
        --8<-- "solutions/day09/internal/ledger/ledger.go"
        ```

    === "memstore.go"

        ```go
        --8<-- "solutions/day09/internal/ledger/memstore.go"
        ```

    === "status.go"

        ```go
        --8<-- "solutions/day09/internal/payment/status.go"
        ```

    === "payment.go"

        ```go
        --8<-- "solutions/day09/internal/payment/payment.go"
        ```

Commit when it's green:

```sh
git add -A && git commit -m "Day 7: ledger.Store and the payment state machine"
```

---

---

## S3 · Finish and explain {#s3-finish-and-explain}

20 minutes.

Finish today's build step until its tests pass. Then answer the question out loud, as you would to a colleague or an interviewer. Take three or four minutes, then open the model answer to compare.

> Explain the typed-nil error bug: why does a function that returns a nil
> pointer as `error` produce a non-nil error? How is an interface laid out
> in memory? How do you prevent the bug?

??? note "Model answer"
    **What's being tested.** Whether you know what an interface value is at
    run time, rather than treating `error` as a pointer. And whether you
    have habits that keep the bug out of a codebase.

    **Senior-level outline.**

    1. **Layout.** An interface value is two words. A non-empty interface
       (`iface`) holds an itab pointer (interface type, concrete type,
       method pointers) and a data pointer. The empty interface (`eface`,
       `any`) holds a type pointer and a data pointer. Itabs are built by
       the compiler or, for dynamic conversions, by the runtime on first
       use, and cached.
    2. **`== nil` means both words are nil.** Converting a
       `(*TransitionError)(nil)` to `error` sets the itab word to
       `*TransitionError` and leaves the data word nil. The interface isn't
       nil, so `err != nil` is true.
    3. **The usual pattern.** `var err *MyErr. If bad { err = &MyErr{} }.
       Return err`, or a helper declared to return `*MyErr` whose result is
       passed on as `error`. Printing it often shows `<nil>`, which makes
       the logs lie.
    4. **Prevention.** Return the literal `nil` on success. Declare locals
       and results as `error`, not as the concrete type. Keep concrete
       error types out of function signatures. Callers inspect them with
       `errors.AsType[*MyErr](err)` (or `errors.As`).
    5. **Detection.** Tests that compare the returned interface with `nil`
       on the success path (today's `TestTransitionTable` does it for every
       legal move). Static analysis catches some cases: staticcheck's
       SA4023 flags a comparison with `nil` whose result is fixed because
       the interface always holds a concrete type. And code review: a
       function returning a named error pointer type is a smell.

    **Follow-ups to expect.**

    - *"What does an interface method call cost?"* An itab load and an
      indirect call. It blocks inlining, and arguments tend to escape to
      the heap because the callee is unknown. A non-pointer value boxed
      into an interface may allocate.
    - *"Can you compare two interfaces?"* Yes, by dynamic type and value,
      but it panics at run time if the dynamic type isn't comparable.
    - *"Can the compiler remove the indirection?"* With PGO (Go 1.21+), hot
      interface calls can be devirtualized behind a type check.
    - *"Is `any` laid out the same way?"* Two words as well, but the first
      is a type pointer, not an itab, since there are no methods.

    **C++ comparison worth saying.** It's like a `std::unique_ptr<Base>`
    or a `std::any` that holds a typed null: the container isn't empty even
    though the pointee is null. The difference is that Go builds this
    state silently, every time a nil pointer is converted to an interface.

    **Where it comes up.** A staple of Go internals rounds and phone
    screens, and on your [interview checklist](../interview/index.md).
    Prepare it for the technical interviews on your
    [company list](../interview/companies.md), such as Cybozu, HENNGE and
    Mujin, whether or not it's asked in exactly this form.

---

## Wrap-up

**Interview checklist items started today:** interface layout and typed nil
(`iface` vs `eface`, itab dispatch, why a nil `*MyError` isn't a nil
`error`). See the [interview checklist](../interview/index.md).

**Further reading** (all free and official):

- [Effective Go: interfaces](https://go.dev/doc/effective_go#interfaces)
- [Go FAQ: why is my nil error value not equal to nil?](https://go.dev/doc/faq#nil_error)
- [The laws of reflection](https://go.dev/blog/laws-of-reflection), on how
  interface values pair a type with a value
- [Tutorial: getting started with generics](https://go.dev/doc/tutorial/generics)
- [Deconstructing type parameters](https://go.dev/blog/deconstructing-type-parameters)
- [Generic interfaces](https://go.dev/blog/generic-interfaces)
- [Go 1.26 release notes](https://go.dev/doc/go1.26), including
  self-referential constraints

**New rows for the [C++ → Go reference](../reference/index.md):** virtual
functions → interfaces. Concepts → constraints. Templates → generics
(GC-shape stenciling). Inheritance → embedding. `std::variant` → a sealed
interface and a type switch.
