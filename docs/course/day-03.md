# Day 3 · Interfaces and generics

Today the ledger moves behind an interface, `ledger.Store`, so the rest of
`payd` never depends on the in-memory implementation (Day 10 adds Postgres
behind the same interface). A second package, `payment`, models the payment
lifecycle as a state machine. The C++ to unlearn: inheritance as the way to
get polymorphism, and templates as the way to get generic code.

| | Session | What you do |
|---|---|---|
| S1 | [Concepts](#s1-concepts) | Implicit interfaces, interface values, method sets, embedding, generics |
| S2 | [Internals and gotchas](#s2-internals-and-gotchas) | Typed nil, comparing interfaces, receivers, call cost, GC-shape stenciling |
| S3 | [Build: the Store interface](#s3-the-store-interface) | Rename to `MemStore`, add `ctx`, `Store`, generic `Totals` |
| S4 | [Build: payment statuses](#s4-payment-statuses) | `Status`, the transition table, `TransitionError` |
| S5 | [Build: the payment entity](#s5-the-payment-entity) | `Payment` with embedded `Timestamps`, `Capture` and `Refund` |
| S6 | [Drill](#s6-drill) | The typed-nil error bug |

**By the end of today** `go test -race ./...` is green, everything outside
`ledger` can depend on `ledger.Store`, and you can draw an interface value
and explain why a nil pointer returned as an `error` isn't `nil`.

| C++ you know | Go you'll use today |
|---|---|
| Abstract base classes, virtual functions | Interfaces, satisfied implicitly |
| A vptr in every polymorphic object | An itab pointer in every interface value |
| `std::any` | `any`, the empty interface |
| Inheritance | Embedding: composition with promoted fields and methods |
| Templates and concepts | Type parameters and constraints |
| `std::variant` and `std::visit` | A sealed interface and a type switch |
| `dynamic_cast` | Type assertions `v.(T)`, type switches, `errors.AsType` |

---

## S1 · Concepts {#s1-concepts}

20 minutes. Read, and run the snippets that look surprising.

### Interfaces are satisfied implicitly

An interface is a set of method signatures. Any type with those methods
satisfies it. There's no `implements`, no base class, and the concrete type
never mentions the interface.

=== "C++"

    ```cpp
    class Store {                    // an abstract base class
     public:
      virtual ~Store() = default;
      virtual Amount balance(const AccountId& id) = 0;
    };

    class MemStore : public Store {  // must name its base
     public:
      Amount balance(const AccountId& id) override;
    };

    void report(Store& s);           // dispatch through MemStore's vptr
    ```

=== "Go"

    ```go
    type Store interface {
        Balance(ctx context.Context, id AccountID) (money.Amount, error)
        // ...
    }

    type MemStore struct{ /* ... */ } // never mentions Store

    func (s *MemStore) Balance(ctx context.Context, id AccountID) (money.Amount, error) { /* ... */ }

    func report(s Store) { /* dispatch through the interface value */ }

    var _ Store = (*MemStore)(nil) // compile-time proof that *MemStore satisfies Store
    ```

C++20 concepts are the closer match for "satisfied by having the right
members", but concepts exist only at compile time. A Go interface is both:
the compiler checks satisfaction wherever a concrete value is assigned to
an interface, and the interface is also a run-time value that dispatches
dynamically. You get virtual calls without inheritance.

Two conventions follow. **Accept interfaces, return structs**:
`NewMemStore` returns `*MemStore`, and code that uses a store takes a
`ledger.Store`. And **keep interfaces small and define them where they're
used**. A report that only needs balances can declare its own
one-method interface, and every `Store` satisfies it without anyone editing
the ledger package. The standard library is built this way: `io.Reader`,
`io.Writer`, `fmt.Stringer` and `error` each have one method.

### Interface values are two words

<div class="illo" data-illo="iface"></div>

An interface value is a tag with two pockets, 16 bytes: `tab` says what
concrete type is inside and where its methods are, `data` points at the value.
The type information travels with the interface value, not inside the object.

??? info "What's happening"
    An interface value is two words, 16 bytes on 64-bit. For an interface with
    methods (the runtime calls it an `iface`), the first word points to an
    **itab** and the second to the data:

    ```text
    var s ledger.Store = ledger.NewMemStore()

    s  ┌───────┬────────┐
       │  tab  │  data  │    two words, 16 bytes
       └───┬───┴────┬───┘
           │        └──────► MemStore{...}   (the data word is the *MemStore itself)
           ▼
       itab
       ├ inter: ledger.Store
       ├ _type: *ledger.MemStore
       └ fun:   Account, Balance, CreateAccount, History, Post   (method pointers)
    ```

    The itab is the vtable, with two differences: there's one per
    (interface, concrete type) pair, not one per class, and it lives with the
    interface value instead of inside the object. `money.Amount` has no hidden
    vptr; only boxing it into an interface pairs it with type information. The
    compiler emits itabs for the conversions it can see. Conversions it can't
    see, such as asserting an `any` to an interface type, build the itab at run
    time on first use and cache it.

    The empty interface `any` (an `eface`) has no methods, so its first word
    points straight at the type descriptor: `(type, data)`. If the dynamic
    value is a pointer, the data word holds it; otherwise it points to a copy
    of the value, which may need an allocation (Day 4).

### Method sets: `T` vs `*T`

The methods of `T` are those with value receivers. The methods of `*T` are
all of them. That decides what an interface can hold:

```go
type T struct{}

func (t *T) String() string { return "T" }

var s fmt.Stringer = T{}  // compile error: T does not implement fmt.Stringer (method String has pointer receiver)
var p fmt.Stringer = &T{} // fine
```

An interface holding a `T` holds a copy. A pointer method on that copy
would change something nobody can see, so Go doesn't allow it. On ordinary
variables the compiler takes the address for you (`v.String()` works if
`v` is addressable), which hides the rule until an interface is involved.

### Embedding is composition, not inheritance

Embedding a type in a struct promotes its fields and methods. Today's
`Payment` embeds `Timestamps`, so `p.CreatedAt` and `p.touch(now)` work on
a `Payment` directly. It looks like inheritance. It isn't:

=== "C++"

    ```cpp
    struct Base {
      virtual std::string name() const { return "base"; }
      std::string hello() const { return "hello from " + name(); }
    };
    struct Derived : Base {
      std::string name() const override { return "derived"; }
    };
    Derived{}.hello();  // "hello from derived": virtual dispatch back into Derived
    ```

=== "Go"

    ```go
    type Base struct{}

    func (Base) Name() string    { return "base" }
    func (b Base) Hello() string { return "hello from " + b.Name() }

    type Derived struct{ Base } // Base's fields and methods are promoted

    func (Derived) Name() string { return "derived" } // shadows; doesn't override

    Derived{}.Hello() // "hello from base": Hello's receiver is the inner Base
    ```

`Derived{}.Hello()` is shorthand for `Derived{}.Base.Hello()`. The
promoted method's receiver is the embedded value, which knows nothing about
the outer struct. There's no `protected`, no virtual dispatch through the
embedded type, and no "is-a": a `Derived` can't be passed where a `Base` is
expected. Polymorphism comes from interfaces only. Interfaces can embed
interfaces too: `io.ReadWriter` is `Reader` plus `Writer`.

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

An interface with a union like `~int64 | ~int32` can only be used as a
constraint, never as the type of a variable: it describes a set of types
to the compiler, not a run-time value. `any` (an alias for `interface{}`)
allows every type, `comparable` allows the types `==` works on, and
`cmp.Ordered` is the standard constraint for `<`. Go 1.26 lifted the rule
that a generic type can't refer to itself in its own type parameter list,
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

### `String` methods, type assertions and type switches

A type with `String() string` satisfies `fmt.Stringer`, and `fmt` uses it
for `%v`. Today's `Status` prints `captured` instead of `5`. To get the
concrete type back out of an interface, use a type assertion or a type
switch, Go's `dynamic_cast`:

```go
st, ok := v.(fmt.Stringer) // comma-ok form: never panics
n := v.(int)               // single-value form: panics if v isn't an int
```

A **sealed interface** with an unexported marker method plus a type switch
is the Go version of `std::variant` and `std::visit`:

```go
type Event interface{ isEvent() } // only this package can add cases

type Authorized struct{ At time.Time }
type Captured struct{ Amount money.Amount }

func (Authorized) isEvent() {}
func (Captured) isEvent()   {}

func describe(ev Event) string {
    switch ev := ev.(type) {
    case Authorized:
        return "authorized at " + ev.At.Format(time.RFC3339)
    case Captured:
        return "captured " + ev.Amount.String()
    default:
        return "unknown event"
    }
}
```

Unlike `std::visit`, the compiler doesn't check that the switch covers
every case. For errors, use `errors.AsType` instead of a type switch: it
walks the wrap chain.

!!! example "Try it: constraints and type switches"
    A type-set constraint that admits named types, a generic with two type
    parameters, and a type switch. Press **Run**, or **Edit** to change it
    first.

    ```go title="examples/tryit/day03-generics/main.go"
    --8<-- "examples/tryit/day03-generics/main.go"
    ```

---

## S2 · Internals and gotchas {#s2-internals-and-gotchas}

20 minutes.

### Typed nil: a nil pointer is not a nil interface

<div class="illo" data-illo="typed-nil"></div>

Returning a nil pointer as an `error` fills the type pocket, so the interface
isn't nil even though the pointer is. Return `nil` literally on success.

??? info "What's happening"
    The most famous Go bug, and today's drill:

    ```go
    func Transition(from, to Status) error {
        var err *TransitionError
        if !CanTransition(from, to) {
            err = &TransitionError{From: from, To: to}
        }
        return err // BUG: converts a nil *TransitionError to a non-nil error
    }

    err := Transition(StatusCreated, StatusAuthorized) // a legal move
    fmt.Println(err != nil) // true
    fmt.Println(err)        // <nil>
    ```

    `return err` converts a `*TransitionError` to `error`, filling both words:
    `tab` points to the itab for `(error, *TransitionError)` and `data` is the
    nil pointer. An interface is `nil` only when **both** words are nil, so
    `err != nil` is true and every caller takes the error path. Printing it
    makes things worse: `Error()` dereferences the nil pointer, `fmt` recovers
    the panic and prints `<nil>`, so the log says there's no error.

    The fix is to `return nil` literally on success and never keep a concrete
    error pointer in a variable you return as `error`. Today's `Transition`
    does exactly that, and `TestTransitionTable` compares the returned
    interface with `nil` for all 9 legal moves to catch the bug.

!!! warning "C++ instinct"
    In C++ a null `Base*` is null whatever its static type. A Go interface
    is a (type, pointer) pair, so a typed null pointer inside it makes a
    non-nil interface. The closest C++ picture is a `std::any` holding a
    null pointer: `has_value()` is true.

!!! example "Try it: the typed-nil error"
    The function returns a nil pointer, and the caller still sees a
    non-nil error. Press **Run**, or **Edit** to change it first.

    ```go title="examples/tryit/day03-typed-nil/main.go"
    --8<-- "examples/tryit/day03-typed-nil/main.go"
    ```

### Nil receivers, and copies inside interfaces

A method with a pointer receiver can be called on a nil pointer. The call
itself is fine; it only panics if the method dereferences the receiver.
That's how the typed-nil error above gets as far as `Error()` before
failing inside it. Some types make a nil receiver meaningful on purpose,
such as a nil `*node` standing for an empty tree.

Storing a struct value in an interface stores a copy. Later changes to
the original aren't visible through the interface. If the interface should
see updates, store a pointer.

### Comparing interfaces can panic

`==` on two interface values is true when the dynamic types are identical
and the values are equal. If the dynamic type isn't comparable (a slice,
map or function), `==` panics at run time:

```go
var a, b any = []int{1}, []int{1}
fmt.Println(a == b) // panic: runtime error: comparing uncomparable type []int
```

The compiler can't catch it, because the types are only known at run time.
A `map[any]V` fails the same way when a key holds a slice: `hash of
unhashable type []int`.

### Embedding exposes everything

Embedding promotes every exported field and method into your type's API,
and can make your type satisfy interfaces you never meant it to. The
classic mistake is `type Cache struct{ sync.Mutex; ... }`: now every caller
can call `c.Lock()`. Use a named field (`mu sync.Mutex`) for anything that
is implementation. `Payment` embeds `Timestamps` on purpose: two exported
fields everyone should see and one unexported helper.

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
    makes an indirect call. The branch is cheap when predicted; the larger
    costs are that the compiler can't inline across it, and that escape
    analysis must assume the unknown callee keeps its arguments, so values
    passed through interfaces tend to end up on the heap (Day 4). An
    assertion to a concrete type, `v.(*T)`, is one compare of the type
    word. An assertion to an interface type needs an itab, looked up in a
    runtime table and cached. Profile-guided optimization (Go 1.21+) can
    devirtualize hot interface calls: given a profile, the compiler adds a
    check for the concrete type it saw most and a direct, inlinable call
    for it.

### Generics aren't templates

!!! info "Internals"
    C++ instantiates a template separately for every type argument. Go
    compiles one instance per **GC shape** (roughly the underlying type,
    with all pointer types sharing a single shape) and passes a hidden
    dictionary with the type-specific details: type descriptors, method
    pointers, itabs. You can see it in this repo: `go build -gcflags=-m`
    and pprof both name the instances `Totals[go.shape.string]` (for
    `AccountID`, whose underlying type is `string`) and
    `Totals[go.shape.struct { ... }]` (for `money.Currency`). Builds stay
    fast and binaries small. The price is that calls to a type parameter's
    methods go through the dictionary, which can be slower than
    hand-specialized code and can block inlining.

So don't assume generics are free the way templates are. They're a good
fit for containers and algorithms over values (`slices`, `maps`,
`Totals`). For behavior, use an interface. When a generic function is hot,
benchmark it against a specialized version.

### Compile-time interface checks

```go
var _ Store = (*MemStore)(nil)
```

The line costs nothing at run time and fails the build with a precise
message when a method is missing or its signature drifts, for example when
you add `ctx` to four methods and forget the fifth. The test file has the
same line from the consumer's side.

---

## S3–S5 · Build {#s3-s5-build}

About 60 minutes: one session per step below.

### Start

Day 2's tests target the old API, and Day 3's tests define the same
helpers (`jpy`, `capture`, `balance`), so delete the old file before you
sync:

```sh
cd ~/code/payd
git rm internal/ledger/ledger_test.go
"$COURSE/scripts/sync-tests.sh" 03 .
go test ./...    # fails to build: no Store, NewMemStore, Totals or payment package yet
```

If Day 2 isn't green, run `"$COURSE/scripts/checkpoint.sh" 02 .` first
(commit before; it overwrites your files), commit its result, then run the
commands above.

Then refactor the ledger in three moves:

1. **Rename** `Ledger` to `MemStore` and `New` to `NewMemStore` with your
   editor's Rename Symbol (gopls), which updates every reference.
2. **Add `ctx context.Context` as the first parameter of every method.**
   Day 6 explains `context`; for now the tests pass `t.Context()` or
   `context.Background()`, and `MemStore` ignores it (`_ context.Context`).
3. **Change `History`** to `History(ctx, id, limit) ([]Posting, error)`,
   newest first. An interface method that every implementation must
   support (Postgres on Day 10) is simpler as a bounded slice and an error
   than as an iterator that holds a connection open while the caller
   loops.

The reference splits the package into `ledger.go` (types, errors, `Store`,
`Totals`) and `memstore.go` (the implementation). The tests don't care
about file names.

### The API to implement

Package `internal/ledger` keeps Day 2's types and errors, and adds:

```go
type Store interface {
    CreateAccount(ctx context.Context, a Account) error
    Account(ctx context.Context, id AccountID) (Account, error)
    Post(ctx context.Context, e Entry) (Entry, error)
    Balance(ctx context.Context, id AccountID) (money.Amount, error)
    History(ctx context.Context, id AccountID, limit int) ([]Posting, error) // newest first; limit <= 0: all
}

func Totals[K comparable](ps []Posting, key func(Posting) K) (map[K]money.Amount, error)

type MemStore struct{ /* unexported fields */ } // implements Store; not safe for concurrent use yet

func NewMemStore() *MemStore

func WithPostings(e Entry, extra ...Posting) Entry // unchanged
```

New package `internal/payment`:

```go
type Status uint8

const (
    StatusCreated Status = iota + 1
    StatusDeclined
    StatusAuthorized
    StatusFailed
    StatusCaptured
    StatusVoided
    StatusPartiallyRefunded
    StatusRefunded
)

func (s Status) String() string // "created", ..., "partially_refunded", "refunded"; "Status(N)" otherwise
func ParseStatus(name string) (Status, error)
func (s Status) Terminal() bool

func CanTransition(from, to Status) bool
func Transition(from, to Status) error // nil, or a *TransitionError

var ErrInvalidTransition error

type TransitionError struct{ From, To Status }

func (e *TransitionError) Error() string
func (e *TransitionError) Is(target error) bool // true for ErrInvalidTransition

var ErrInvalidAmount error

type Timestamps struct {
    CreatedAt time.Time
    UpdatedAt time.Time
}

type Payment struct {
    ID         string
    MerchantID string
    Amount     money.Amount // authorized amount
    Captured   money.Amount
    Refunded   money.Amount
    Status     Status
    Timestamps
}

func New(id, merchantID string, amount money.Amount, now time.Time) (*Payment, error)
func (p *Payment) Decline(now time.Time) error
func (p *Payment) Fail(now time.Time) error
func (p *Payment) Authorize(now time.Time) error
func (p *Payment) Void(now time.Time) error
func (p *Payment) Capture(amount money.Amount, now time.Time) error
func (p *Payment) Refund(amount money.Amount, now time.Time) error
```

The lifecycle the tests encode:

```mermaid
stateDiagram-v2
  [*] --> created
  created --> declined
  created --> authorized
  created --> failed
  authorized --> captured
  authorized --> voided
  captured --> partially_refunded
  captured --> refunded
  partially_refunded --> partially_refunded
  partially_refunded --> refunded
  declined --> [*]
  failed --> [*]
  voided --> [*]
  refunded --> [*]
```

Rules the tests check:

- **Ledger:** every Day 2 rule still holds, now through `Store`. `History`
  returns newest first; `limit <= 0` means all, and a limit above the
  count returns everything. An unknown account is now
  `ErrAccountNotFound`. The slice `History` returns belongs to the caller:
  changing it doesn't change the store.
- **Totals** sums each group starting from zero in the group's currency. A
  group that mixes currencies returns an error matching
  `money.ErrCurrencyMismatch`.
- **Statuses:** `String` and `ParseStatus` round-trip all eight names,
  `Status(0)` prints `Status(0)`, and an unknown name is an error.
  Declined, failed, voided and refunded are terminal.
- **Transitions:** all 64 (from, to) pairs are checked against the
  diagram. A legal move returns an `error` that is `nil` as an interface.
  An illegal one returns a `*TransitionError` with `From` and `To` set,
  matching `ErrInvalidTransition` with `errors.Is`.
- **New** rejects a zero, negative or currency-less amount with
  `ErrInvalidAmount`. `Captured` and `Refunded` start at zero in the
  payment's currency, and `CreatedAt == UpdatedAt == now`.
- **Capture** works only from authorized (`ErrInvalidTransition`
  otherwise) and needs `0 < amount <= Amount` in the same currency
  (`ErrInvalidAmount`). Partial capture is allowed.
- **Refund** needs `0 < amount <= Captured - Refunded` in the same
  currency (`ErrInvalidAmount`). Refunding exactly the rest moves to
  refunded; less moves to partially refunded. After a full refund, any
  refund is `ErrInvalidTransition`.
- **Check the transition before the amount**, so an illegal move reports
  `ErrInvalidTransition` even when the amount is also wrong.
- On error a payment is unchanged. On success `UpdatedAt` is `now`;
  `CreatedAt` never changes.

### S3 · The Store interface {#s3-the-store-interface}

Do the three refactoring moves from Start, then add `Store` and the
`var _ Store = (*MemStore)(nil)` line, so the compiler lists every method
whose signature doesn't match yet. Write `Totals`, and use it twice: in
`validate` to sum by currency, and in `Post` to sum the deltas by account
before adding them to the current balances. For `History`, walk the
account's postings with `slices.Backward`, stop at the limit, and return a
fresh slice.

```sh
go test ./internal/ledger
```

### S4 · Payment statuses {#s4-payment-statuses}

Create `internal/payment/status.go`: `Status` with `iota + 1`, a names
array, `String`, `ParseStatus`, `Terminal`, the transitions as a
`map[Status][]Status`, `CanTransition`, `ErrInvalidTransition`,
`TransitionError` and `Transition`. Both test files are in package
`payment_test`, so stub `New` and the `Payment` methods to get the package
compiling, then:

```sh
go test -run 'Status|Terminal|Transition' ./internal/payment
```

### S5 · The payment entity {#s5-the-payment-entity}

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
through `go generate` as a module tool (`go get -tool`); check that the
version it records builds with Go 1.26.

??? example "Today's tests"

    === "memstore_test.go"

        ```go
        --8<-- "solutions/day03/internal/ledger/memstore_test.go"
        ```

    === "status_test.go"

        ```go
        --8<-- "solutions/day03/internal/payment/status_test.go"
        ```

    === "payment_test.go"

        ```go
        --8<-- "solutions/day03/internal/payment/payment_test.go"
        ```

??? tip "Hint 1: let the compiler drive the refactor"
    After the renames, add the `var _ Store = (*MemStore)(nil)` line
    first. Every method with a missing `ctx` or a wrong result type shows
    up as one precise compile error. A parameter you don't use yet can be
    named `_`: `func (s *MemStore) Balance(_ context.Context, id AccountID)`.

??? tip "Hint 2: Totals"
    One map, one loop. For each posting, compute `k := key(p)`; if `k`
    isn't in the map yet, start from `money.New(0, p.Amount.Currency())`;
    then `Add`. `money.Amount.Add` already returns a `*MismatchError`
    (which matches `ErrCurrencyMismatch`) for a mixed group and
    `ErrOverflow` on overflow, so return `nil, err` and let it through. In
    `Post`, `Totals(e.Postings, func(p Posting) AccountID { return p.Account })`
    gives each account's delta; add it to the current balance into a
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
    `left, err := p.Captured.Sub(p.Refunded)`; the target is `StatusRefunded` if `amount == left`, else
    `StatusPartiallyRefunded`; check that transition, then the amount
    against `left`, then add to `Refunded` and move. One `checkAmount(amount,
    limit)` helper covers the currency, sign and limit checks for both.

??? success "Reference solution"

    === "ledger.go"

        ```go
        --8<-- "solutions/day03/internal/ledger/ledger.go"
        ```

    === "memstore.go"

        ```go
        --8<-- "solutions/day03/internal/ledger/memstore.go"
        ```

    === "status.go"

        ```go
        --8<-- "solutions/day03/internal/payment/status.go"
        ```

    === "payment.go"

        ```go
        --8<-- "solutions/day03/internal/payment/payment.go"
        ```

Commit when it's green:

```sh
git add -A && git commit -m "Day 3: ledger.Store and the payment state machine"
```

---

## S6 · Drill {#s6-drill}

20 minutes. Set the timer, answer out loud as if to an interviewer (aim
for 3–4 minutes), then open the model answer and compare.

> Explain the typed-nil error bug: why does a function that returns a nil
> pointer as `error` produce a non-nil error, how is an interface laid out
> in memory, and how do you prevent it?

??? note "Model answer"
    **What's being tested.** Whether you know what an interface value is at
    run time, rather than treating `error` as a pointer, and whether you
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
    3. **The usual pattern.** `var err *MyErr; if bad { err = &MyErr{} };
       return err`, or a helper declared to return `*MyErr` whose result is
       passed on as `error`. Printing it often shows `<nil>`, which makes
       the logs lie.
    4. **Prevention.** Return the literal `nil` on success. Declare locals
       and results as `error`, not as the concrete type. Keep concrete
       error types out of function signatures; callers inspect them with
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
functions → interfaces; concepts → constraints; templates → generics
(GC-shape stenciling); inheritance → embedding; `std::variant` → a sealed
interface and a type switch.
