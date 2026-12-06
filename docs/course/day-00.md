# Day 0 · Go in an hour

Read this before Day 1, or keep it open as a phrasebook. Each section is one
piece of everyday Go: a short snippet, what it means, and the C++ you already
know. The **syntax lookup** in the header searches these same sections from
any page, so you never have to leave the day you're on.

No setup needed: complete programs have a **Run** button.

## The shape of a Go program {#shape}

```go
package main

import "fmt"

func main() {
	name := "payd"
	fmt.Println("hello from", name)
}
```

That's a whole program. `package main` plus `func main` makes an executable.
There are no headers, no build files beyond one `go.mod`, and no
semicolons: the compiler inserts them at line ends, which is why `{` must
stay on the same line as `func` or `if`.

| You type | It does | C++ equivalent |
|---|---|---|
| `go run .` | compiles and runs the package in this directory | a build plus `./a.out` |
| `go build ./...` | compiles every package below here | `cmake --build` |
| `go test ./...` | runs every `_test.go` file | ctest with a test framework built in |
| `go vet ./...` | flags suspicious code | `clang-tidy`, the important checks |
| `gofmt -w .` | formats everything one way | `clang-format`, except nobody argues about the config |

Go is garbage collected, compiles to a single static binary, and keeps the
language small: no classes, no inheritance, no exceptions, no operator
overloading, no implicit conversions. What it has instead is below.

## Syntax lookup {#syntax}

### Packages and imports { #packages data-keywords="package import module go.mod namespace include header" }

```go
package money

import (
	"errors"
	"fmt"

	"github.com/google/uuid"
)
```

A package is a directory of `.go` files sharing one namespace. You refer to
an import by its last path element: `errors.New`, `uuid.New`. An unused
import is a compile error, not a warning.

**C++:** `#include` plus a namespace and a library target, with no textual
inclusion and no include guards.

### Exported names { #exported data-keywords="public private capital uppercase lowercase visibility export internal" }

```go
type Amount struct { // exported: starts with a capital letter
	minor int64      // unexported: only package money sees it
}

func New(m int64) Amount { return Amount{minor: m} }
```

Capitalised names are visible outside the package; lowercase names aren't.
That's the only access control. Packages under an `internal/` directory can
only be imported by code next to them.

**C++:** `public:` and `private:`, decided by the first letter, at package
level rather than class level.

### Variables and `:=` { #variables data-keywords="var := short declaration auto zero value declare assign" }

```go
var n int         // 0: every type has a zero value
var name = "payd" // type inferred from the right
count := 3        // short form: declare and assign, inside functions only
a, b := 1, "x"    // several at once
a, b = 2, "y"     // plain = assigns to existing variables
```

Nothing is ever uninitialised. Numbers start at `0`, strings at `""`,
booleans at `false`, and pointers, slices, maps, channels and interfaces at
`nil`. Unused local variables are a compile error.

**C++:** `auto count = 3;`, and `T x{};` everywhere, so reading garbage is
impossible.

### Basic types { #types data-keywords="int int64 uint8 byte rune string float64 bool conversion cast" }

```go
var i int = 42         // 64-bit on every platform the course uses
var u uint8 = 255      // sized types: int8...int64, uint8...uint64
var f float64 = 3.5
var s string = "héllo" // immutable UTF-8 bytes
var b byte = s[0]      // byte is uint8
var r rune = 'é'       // rune is int32, one Unicode code point
total := float64(i) + f // conversions are always explicit
```

There are no implicit numeric conversions, even from `int32` to `int64`.
`len(s)` counts bytes, not characters; `for _, r := range s` walks runes.

**C++:** `std::int64_t`, `std::uint8_t`, `double`, and an immutable
`std::string` of UTF-8, with `static_cast` required everywhere.

### Constants and `iota` { #constants data-keywords="const iota enum constexpr" }

```go
const MaxRetries = 3

type State int

const (
	Pending State = iota // 0
	Authorized           // 1
	Captured             // 2
)
```

Constants exist only at compile time. `iota` counts up through a `const`
block, which is how Go writes enums.

**C++:** `constexpr` and `enum class`, minus the type safety on the enum: a
`State` is just an `int` with a name.

### Functions and multiple results { #functions data-keywords="func function return multiple results tuple named" }

```go
func divide(a, b int) (int, error) {
	if b == 0 {
		return 0, errors.New("divide by zero")
	}
	return a / b, nil
}

q, err := divide(7, 2)
```

Types come after names, and the result list comes after the parameters.
Parameters that share a type share it: `a, b int`. A function can return
several values; by convention an `error` comes last.

**C++:** `auto divide(int a, int b) -> std::pair<int, Error>`, unpacked with
structured bindings.

### Errors { #errors data-keywords="error err != nil errors.Is errors.As wrap %w exception expected" }

```go
f, err := os.Open(path)
if err != nil {
	return fmt.Errorf("open config: %w", err) // wrap with context
}
defer f.Close()

if errors.Is(err, fs.ErrNotExist) { /* match a sentinel */ }
if pe, ok := errors.AsType[*fs.PathError](err); ok { _ = pe.Path }
```

An error is an ordinary value implementing `Error() string`. You check it
right after the call, add context with `%w`, and return it. Callers match
with `errors.Is` (a specific value) or `errors.AsType` (a type). Day 1 covers
this in depth.

**C++:** `std::expected<T, E>` and checking it every time. Exceptions are
reserved for `panic`, which you rarely use.

### Pointers { #pointers data-keywords="pointer * & address dereference nil reference new" }

```go
x := 10
p := &x   // *int
*p = 20   // x is now 20
acct := &Account{Name: "ops"} // address of a new value
acct.Name = "dev"             // no -> : the dot dereferences
```

Pointers exist, but there's no pointer arithmetic and no manual `delete`.
Returning the address of a local is fine: escape analysis moves it to the
heap, and the garbage collector frees it.

**C++:** `T*` without arithmetic, and `new` without `delete`. There are no
references; pass a pointer when the callee must modify.

### Structs { #structs data-keywords="struct type field composite literal constructor NewX embedding" }

```go
type Account struct {
	ID      string
	Balance int64
}

a := Account{ID: "acc_1"} // Balance is 0
b := Account{}            // all fields zero
a.Balance += 500
```

Structs are plain data: no constructors, destructors or inheritance. When
setup needs work or validation, write a `NewAccount(...)` function; otherwise
make the zero value useful. Assigning a struct copies it.

**C++:** an aggregate `struct` with designated initialisers.

### Methods and receivers { #methods data-keywords="method receiver this value pointer func (a T)" }

```go
func (a Amount) String() string { return fmt.Sprint(a.minor) } // value receiver
func (l *Ledger) Post(e Entry) error { /* ... */ }             // pointer receiver
```

A method is a function with a **receiver** before its name; the receiver
is the explicit `this`. A value receiver works on a copy, a pointer receiver
can change the original. Pick one kind per type.

**C++:** a member function. `(a Amount)` is a `const` member called on a copy,
`(l *Ledger)` a non-const member.

### Interfaces { #interfaces data-keywords="interface implements satisfy duck typing virtual abstract any" }

```go
type Store interface {
	Get(id string) (Account, error)
	Put(a Account) error
}

// memStore satisfies Store just by having both methods.
func NewService(s Store) *Service { return &Service{store: s} }
```

An interface is a set of methods. Any type with those methods satisfies it,
with no `implements` keyword, so you define interfaces where they're used,
and keep them small. `any` holds a value of any type.

**C++:** an abstract base class you never inherit from: closer to a concept
checked at run time, dispatched through a vtable-like table.

### Slices { #slices data-keywords="slice [] append len cap make vector span s[a:b]" }

```go
nums := []int{1, 2, 3}
nums = append(nums, 4)   // may reallocate: always assign back
part := nums[1:3]        // [2 3], shares memory with nums
buf := make([]byte, 0, 64) // length 0, capacity 64
fmt.Println(len(nums), cap(buf))
```

A slice is a pointer, a length and a capacity over an array. Copying a slice
copies those three words, not the elements, so two slices can see the same
data. Day 2 shows the aliasing traps.

**C++:** `std::span<T>` that can grow like a `std::vector`.

### Maps { #maps data-keywords="map hash dictionary unordered_map delete comma ok" }

```go
balances := map[string]int64{"alice": 100}
balances["bob"] = 50
v, ok := balances["carol"] // 0, false: missing keys read as zero
delete(balances, "alice")
for name, bal := range balances { _, _ = name, bal } // random order
```

Reading a missing key returns the zero value; use `v, ok :=` to tell.
Writing to a `nil` map panics, so create maps with a literal or `make`.
Iteration order is deliberately random.

**C++:** `std::unordered_map<K, V>`, held by reference.

### Arrays { #arrays data-keywords="array [N] fixed size std::array" }

```go
var key [32]byte        // fixed size, part of the type
grid := [2][3]int{}     // all zero
copyOfKey := key        // copies all 32 bytes
```

Arrays are values with their length in the type. You rarely use them
directly: slices are the everyday sequence.

**C++:** `std::array<T, N>`.

### Loops and `range` { #loops data-keywords="for range while loop iterate break continue label" }

```go
for i := 0; i < 3; i++ { }      // classic
for n > 0 { n-- }               // while
for { break }                   // forever
for i, v := range []string{"a", "b"} { _, _ = i, v } // index, copy of value
for i := range 10 { _ = i }     // 0..9
```

`for` is the only loop keyword. `range` walks slices, maps, strings (by
rune), channels, integers and iterator functions. The value is a copy of the
element.

**C++:** `for`, `while` and range-based `for (auto v : xs)`, all spelled `for`.

### `if` and `switch` { #if-switch data-keywords="if else switch case fallthrough condition init statement" }

```go
if err := save(); err != nil { // init statement, scoped to the if
	return err
}

switch state {
case Pending, Authorized:
	retry()
case Captured:
	done()
default:
	panic("unknown state")
}
```

No parentheses around conditions, braces always required. `switch` cases
don't fall through, so there's no `break`; a `switch` with no value replaces
an `if`/`else` chain.

**C++:** `if (auto err = save(); err)` from C++17, and a `switch` where every
case ends in `break`.

### `defer`, `panic` and `recover` { #defer data-keywords="defer panic recover cleanup raii finally destructor" }

```go
func copyFile(dst, src string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close() // runs when copyFile returns, however it returns
	// ...
	return nil
}
```

`defer` schedules a call for when the function returns; several run last
first. `panic` stops normal execution for bugs and broken invariants;
`recover` inside a deferred function catches one. Don't use them for
ordinary errors.

**C++:** a scope guard, which is RAII without writing a class. `panic` is
closer to `std::terminate` than to `throw`.

### Closures { #closures data-keywords="func literal lambda closure anonymous capture callback" }

```go
counter := 0
inc := func() int {
	counter++ // captures counter by reference
	return counter
}
inc()
sort.Slice(xs, func(i, j int) bool { return xs[i] < xs[j] })
```

Function literals capture the variables they use by reference, and those
variables live as long as the closure does. Functions are values: pass
them, store them, return them.

**C++:** a lambda with `[&]` capture, where captured locals are kept alive
for you.

### Generics { #generics data-keywords="generics type parameter [T any] comparable constraint template" }

```go
func Map[T, U any](xs []T, f func(T) U) []U {
	out := make([]U, 0, len(xs))
	for _, x := range xs {
		out = append(out, f(x))
	}
	return out
}

type Set[T comparable] map[T]struct{}

lengths := Map([]string{"go", "c++"}, func(s string) int { return len(s) })
```

Type parameters go in square brackets with a constraint: `any`,
`comparable`, or an interface such as `~int | ~int64`. Usually the compiler
infers them at the call site.

**C++:** `template <typename T>` with concepts, but compiled once per shape
rather than once per type.

### Goroutines { #goroutines data-keywords="go goroutine thread concurrency async spawn WaitGroup" }

```go
var wg sync.WaitGroup
for _, url := range urls {
	wg.Go(func() { fetch(url) }) // each call in its own goroutine
}
wg.Wait()

go log.Println("fire and forget") // the go statement
```

`go f()` runs `f` concurrently and returns at once. Goroutines start with a
few KB of stack and are scheduled by the runtime onto OS threads, so
thousands are normal. Every goroutine needs a way to finish (Day 6).

**C++:** `std::jthread`, but cheap enough to start one per request.

### Channels and `select` { #channels data-keywords="chan channel <- send receive select close buffered queue" }

```go
jobs := make(chan int, 10) // buffered channel of int
go func() {
	for i := range 3 {
		jobs <- i // send
	}
	close(jobs)
}()
for j := range jobs { fmt.Println(j) } // receive until closed

select {
case v := <-results:
	use(v)
case <-ctx.Done():
	return ctx.Err()
}
```

A channel passes values between goroutines; sends and receives block until
the other side is ready (or the buffer has room). `select` waits on several
channel operations at once. `<-chan T` is receive-only, `chan<- T`
send-only.

**C++:** a thread-safe bounded queue built into the language, with `poll()`
across queues as `select`.

### Type assertions and switches { #assertions data-keywords="type assertion x.(T) type switch .(type) dynamic_cast any_cast" }

```go
var v any = 42
n, ok := v.(int) // 42, true; without ok, a wrong type panics

switch x := v.(type) {
case int:
	fmt.Println("int", x)
case string:
	fmt.Println("string", x)
}
```

An interface value stores a dynamic type. `v.(T)` gets it out; a type switch
branches on it.

**C++:** `dynamic_cast` and `std::any_cast`, or `std::visit` over a variant.

### Variadic functions { #variadic data-keywords="... variadic args spread parameter pack" }

```go
func sum(xs ...int) int {
	total := 0
	for _, x := range xs {
		total += x
	}
	return total
}

sum(1, 2, 3)
nums := []int{4, 5}
sum(nums...) // spread a slice
```

`xs ...int` collects any number of arguments into a slice; `nums...` passes
a slice's elements as the arguments.

**C++:** a parameter pack, or `std::initializer_list`.

### The blank identifier `_` { #blank data-keywords="_ blank underscore ignore unused" }

```go
for _, v := range xs { use(v) } // ignore the index
_, err := fmt.Println("hi")     // ignore a result
var _ Store = (*memStore)(nil)  // compile-time check: memStore satisfies Store
import _ "net/http/pprof"       // import only for its side effects
```

Go rejects unused variables and imports, so `_` says "I'm ignoring this on
purpose".

**C++:** `std::ignore`, or `[[maybe_unused]]`.

### Struct tags { #tags data-keywords="struct tag json backtick reflection field annotation" }

```go
type Payment struct {
	ID     string `json:"id"`
	Amount int64  `json:"amount_minor"`
	Note   string `json:"note,omitempty"`
}
```

A tag is a string attached to a field and read through reflection, here by
`encoding/json` to pick the JSON key. Backticks make a raw string literal.

**C++:** no equivalent; closest to an attribute a serialisation library
reads at run time.

## What next

That's the vocabulary. Day 1 starts using it for real: modules, zero values
and errors as values, in your own `payd` repo.
