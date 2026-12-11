# Day 0 · Go from zero

Day 1 jumps straight into real code. So this page teaches every piece of Go
syntax the course uses, and explains each one before using it. Read it top
to bottom once (about an hour), then keep it as a phrasebook.

Each section has a short snippet, what it means, the C++ you already know,
and links to the official docs on go.dev. You don't have to come back here
to look things up:

- The **Go syntax** bar in the header (Ctrl+K) searches these sections from
  any page and opens them in a small card.
- Every code block has a **Syntax** button that underlines Go syntax in place.
  Click an underline for the official docs.
- Each day starts with a **New Go syntax on this page** list. Click an entry
  to open its lesson from here.

Want to type along? [A Tour of Go](https://go.dev/tour/) is the official
interactive tutorial. Blocks here that hold a whole program have a **Run**
button.

## Part 1 · Reading Go {#part-reading}

### The shape of a Go program { #shape data-keywords="program main hello world package main func main go run build gofmt semicolon brace comment" }

```go
// Package main makes an executable; main is where it starts.
package main

import "fmt"

/* Block comments exist too, but // is what you'll see. */
func main() {
	name := "payd"
	fmt.Println("hello from", name)
}
```

That's a whole program. `package main` plus `func main()` makes an
executable. There are no headers and no build files beyond one `go.mod`.

- **No semicolons.** The compiler adds them at line ends. That's why `{` must
  stay on the same line as `func`, `if` or `for`: a newline before it would
  end the statement.
- **One format.** `gofmt` lays out every Go file the same way, with tabs for
  indentation. Run it, and never argue about style.
- **Comments.** A comment right above a declaration that starts with its name
  (`// Amount is ...`) becomes its documentation.

| You type | It does | C++ equivalent |
|---|---|---|
| `go run .` | compiles and runs the package in this directory | a build plus `./a.out` |
| `go build ./...` | compiles every package below here | `cmake --build` |
| `go test ./...` | runs every `_test.go` file | ctest with a test framework built in |
| `go vet ./...` | flags suspicious code | `clang-tidy`, the important checks |
| `gofmt -w .` | formats everything | `clang-format`, with no config to argue about |

**C++:** a single `main.cpp` with no headers, no `CMakeLists.txt`, and a
formatter everyone uses.

**Go docs:** [Tutorial: Get started with Go](https://go.dev/doc/tutorial/getting-started) · [How to write Go code](https://go.dev/doc/code) · [Spec: Semicolons](https://go.dev/ref/spec#Semicolons)

### How to read a declaration { #reading data-keywords="declaration order name type syntax read left to right params parameter signature" }

<div class="illo" data-illo="decl-anatomy"></div>

Go writes the **name first and the type second**, everywhere: variables,
parameters, struct fields, results. A declaration starts with a keyword that
says what kind of thing it is (`var`, `const`, `type`, `func`), and then you
read it left to right.

<div class="illo" data-illo="read-type"></div>

| Go | Read it as | C++ |
|---|---|---|
| `var n int` | n is an int | `int n;` |
| `var p *int` | p is a pointer to int | `int* p;` |
| `var xs []string` | xs is a slice of strings | `std::vector<std::string> xs;` |
| `var m map[string]int` | m is a map from string to int | `std::unordered_map<std::string, int> m;` |
| `var fn func(int) error` | fn is a function from int to error | `std::function<Error(int)> fn;` |
| `func f(a int) string` | f takes an int called a and returns a string | `std::string f(int a);` |

Nothing in Go is read inside out the way C's `int (*fp)(int)` is.

**C++:** the same information in the opposite order: `Type name` becomes
`name Type`.

**Go docs:** [Blog: Go's declaration syntax](https://go.dev/blog/declaration-syntax) · [Spec: Declarations and scope](https://go.dev/ref/spec#Declarations_and_scope)

### Packages and imports { #packages data-keywords="package import module go.mod namespace include header alias path" }

```go
package money // every file in this directory says the same

import (
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
)

func Label(code string) string {
	return strings.ToUpper(code) // package name, dot, exported name
}
```

- A **package** is a directory of `.go` files that share one namespace. The
  first line of each file names it.
- A **module** is a tree of packages with a `go.mod` at the top, which names
  the module and pins its dependencies.
- `import` takes paths in quotes. You then use a package by its last path
  element: `strings.ToUpper`, `uuid.New`. Group several imports in
  parentheses, standard library first.
- An unused import is a compile error, not a warning.

**C++:** `#include` plus a namespace plus a library target, with no textual
inclusion and no include guards.

**Go docs:** [Spec: Packages](https://go.dev/ref/spec#Packages) · [Spec: Import declarations](https://go.dev/ref/spec#Import_declarations) · [How to write Go code](https://go.dev/doc/code)

### Exported names { #exported data-keywords="public private capital uppercase lowercase visibility export internal" }

```go
type Amount struct { // exported: starts with a capital letter
	minor int64      // unexported: only package money sees it
}

func New(m int64) Amount { return Amount{minor: m} } // exported
func clamp(v int64) int64 { return v }               // unexported
```

Capitalised names are visible outside the package. Lowercase names aren't.
That's the only access control, and it works at package level, not class
level. Packages under an `internal/` directory can only be imported by code
next to them.

**C++:** `public:` and `private:`, decided by the first letter.

**Go docs:** [Spec: Exported identifiers](https://go.dev/ref/spec#Exported_identifiers) · [Effective Go: Names](https://go.dev/doc/effective_go#names)

## Part 2 · Values

### Variables, `:=` and zero values { #variables data-keywords="var := short declaration auto zero value declare assign nil shadow" }

```go
var n int          // name, then type. n is 0: every type has a zero value
var name = "payd"  // type left out: inferred from the value
var (              // several at once
	host = "localhost"
	port = 8080
)

func run() {
	count := 3      // short form: declare and assign. Only inside functions
	a, b := 1, "x"  // two new variables at once
	a, b = 2, "y"   // plain = assigns to variables that already exist
	count++
	_, _, _ = count, a, b
}
```

- `var name Type = value` is the full form. You can drop the type or the
  value, not both.
- `:=` declares new variables, and their types come from the right side.
  At least one name on the left must be new.
- Nothing is ever uninitialised. The **zero value** is `0` for numbers, `""`
  for strings, `false` for booleans, and `nil` for pointers, slices, maps,
  channels, functions and interfaces.
- An unused local variable is a compile error.
- Careful: `:=` inside an `if` or loop declares a *new* variable that hides
  an outer one with the same name.

**C++:** `auto count = 3;`, and `T x{};` everywhere, so reading garbage is
impossible.

**Go docs:** [Spec: Variable declarations](https://go.dev/ref/spec#Variable_declarations) · [Spec: Short variable declarations](https://go.dev/ref/spec#Short_variable_declarations) · [Spec: The zero value](https://go.dev/ref/spec#The_zero_value)

### Basic types { #types data-keywords="int int64 uint8 byte rune string float64 bool complex size" }

| Type | Holds | C++ |
|---|---|---|
| `bool` | `true`, `false` | `bool` |
| `int`, `uint` | 64-bit on every platform the course uses | `std::int64_t`, `std::uint64_t` |
| `int8` ... `int64`, `uint8` ... `uint64` | sized integers | `std::int8_t` ... |
| `float32`, `float64` | IEEE floats | `float`, `double` |
| `string` | immutable UTF-8 bytes | `const std::string` |
| `byte` | another name for `uint8` | `std::uint8_t` |
| `rune` | another name for `int32`, one Unicode code point | `char32_t` |

```go
var i int = 42
var f float64 = 3.5
var ok bool
total := float64(i) + f // mixing types needs an explicit conversion
```

Integer overflow wraps (it's defined, not undefined behaviour), and integer
division truncates toward zero.

**C++:** the fixed-width types from `<cstdint>`, with no implicit
conversions between them.

**Go docs:** [Spec: Numeric types](https://go.dev/ref/spec#Numeric_types) · [Spec: String types](https://go.dev/ref/spec#String_types)

### Strings, bytes and runes { #strings data-keywords="string rune byte quote backquote raw string literal utf-8 len index builder concatenation" }

```go
s := "héllo\n"           // double quotes: escapes like \n work
raw := `C:\path\no\escapes
can span lines`           // backquotes: a raw string
r := 'é'                  // single quotes: a rune (int32), not a string

fmt.Println(len(s))       // 7: len counts bytes, and é is 2 bytes in UTF-8
b := s[0]                 // a byte: 'h'
for i, r := range s {     // range walks runes, with their byte offsets
	fmt.Println(i, string(r))
}

var sb strings.Builder    // build strings without copying each time
sb.WriteString("payd")
greeting := "hi " + sb.String() // + concatenates
_, _, _ = raw, b, greeting
```

Strings are immutable. Indexing gives a byte. To change bytes, convert to
`[]byte` and back.

**C++:** an immutable `std::string` of UTF-8, `R"(...)"` for raw strings, and
`char32_t` for runes.

**Go docs:** [Spec: String literals](https://go.dev/ref/spec#String_literals) · [Spec: Rune literals](https://go.dev/ref/spec#Rune_literals) · [Blog: Strings, bytes, runes and characters](https://go.dev/blog/strings)

### Conversions { #conversions data-keywords="conversion cast static_cast int64() string() []byte strconv Itoa Atoi" }

```go
var small int32 = 7
big := int64(small)        // T(x) converts; nothing converts implicitly
f := float64(big) / 2      // 3.5
n := int(f)                // 3: truncates

data := []byte("payd")     // string to bytes (copies)
text := string(data)       // and back

s := strconv.Itoa(42)      // number to text: "42", NOT string(42)
v, err := strconv.Atoi("42")
_, _, _, _ = n, text, s, v
_ = err
```

`T(x)` is the only conversion syntax. Watch out: `string(65)` is `"A"`, the
character with code 65. Use `strconv` for numbers to text.

**C++:** `static_cast<T>(x)`, written everywhere. `std::to_string` and
`std::stoi`.

**Go docs:** [Spec: Conversions](https://go.dev/ref/spec#Conversions) · [strconv package](https://pkg.go.dev/strconv)

### Constants and `iota` { #constants data-keywords="const iota enum constexpr untyped" }

```go
const MaxRetries = 3 // untyped: becomes whatever numeric type it's used as

type State int

const (
	Pending    State = iota // 0
	Authorized              // 1: the expression repeats, iota counts up
	Captured                // 2
)

const (
	_  = iota             // skip 0
	KB = 1 << (10 * iota) // 1024
	MB                    // 1048576
)
```

Constants exist only at compile time: numbers, strings and booleans. In a
`const ( ... )` block, a line with no value repeats the previous expression,
and `iota` is its line number from 0. That's how Go writes enums.

**C++:** `constexpr` and `enum`, without `enum class`'s scoping.

**Go docs:** [Spec: Constant declarations](https://go.dev/ref/spec#Constant_declarations) · [Spec: Iota](https://go.dev/ref/spec#Iota) · [Blog: Constants](https://go.dev/blog/constants)

### Operators { #operators data-keywords="operator ++ -- increment ternary bit clear &^ shift modulo comparison" }

Most operators are C++'s: `+ - * / %`, `== != < <= > >=`, `&& || !`,
`& | ^ << >>`, and `+=` and friends. The differences:

```go
i++         // a statement: no y := i++, and no ++i
x := a &^ b // AND NOT: clears in a the bits set in b
s := "a" + "b"
same := p1 == p2 // structs and arrays compare field by field
max := a
if b > a {  // no ternary ?: operator; use an if
	max = b
}
```

- No operator overloading, so `+` on your own types won't compile.
- `<-` is the channel operator ([Channels](#channels)), `&` and `*` are
  pointers ([Pointers](#pointers)).

**C++:** the same operators, minus `?:`, `->`, `++i`, and overloading.

**Go docs:** [Spec: Operators](https://go.dev/ref/spec#Operators) · [Spec: IncDec statements](https://go.dev/ref/spec#IncDec_statements)

### Printing and fmt verbs { #printing data-keywords="fmt Println Printf Sprintf Errorf verb %v %+v %d %s %q %T %w %x format Stringer" }

```go
package main

import "fmt"

type Point struct{ X, Y int }

func main() {
	p := Point{1, 2}
	fmt.Println("plain:", p, 42)       // spaces between, newline at end
	fmt.Printf("%v %+v %T\n", p, p, p) // {1 2} {X:1 Y:2} main.Point
	fmt.Printf("%d %5d %x %q\n", 7, 7, 255, "hi")
	fmt.Printf("%.2f %s %%\n", 3.14159, "text")
	label := fmt.Sprintf("%s-%03d", "pay", 7) // returns the string
	fmt.Println(label)
}
```

| Verb | Prints |
|---|---|
| `%v` | any value in its default form. `%+v` adds field names |
| `%T` | the value's type |
| `%d`, `%x` | integer in decimal, hex |
| `%s`, `%q` | string, double-quoted string |
| `%f`, `%.2f` | float, with 2 decimals |
| `%w` | in `fmt.Errorf` only: wraps an error ([Errors](#errors)) |
| `%%` | a literal % |

If a type has a `String() string` method, `%v` and `Println` use it.

**C++:** `std::format` and `std::println`, with `{}` as `%v`.

**Go docs:** [fmt: Printing](https://pkg.go.dev/fmt#hdr-Printing)

## Part 3 · Functions

### Declaring functions { #functions data-keywords="func function declare parameter argument order return signature call overload default by value" }

```go
package main

import "fmt"

// func, name, (parameters), result type, body.
func add(a int, b int) int {
	return a + b
}

// Neighbouring parameters of the same type share it.
func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// No result: leave it out.
func greet(name string) {
	fmt.Println("hello,", name)
}

func main() {
	fmt.Println(add(2, 3), clamp(15, 0, 10))
	greet("gopher")
}
```

Read a signature left to right: `func clamp(v, lo, hi int) int` is "function
clamp takes ints v, lo and hi, and returns an int". The picture in
[How to read a declaration](#reading) labels each part.

- **Parameter order:** name, then type. `a, b int` means both are `int`.
- **Result:** after the parentheses. No result, no type. Several results
  go in parentheses ([next section](#results)).
- **Arguments are copied.** Pass a pointer when the function must change
  the caller's value ([Pointers](#pointers)).
- No overloading and no default arguments: one name, one signature.
- Declaration order doesn't matter: `main` can call `add` defined below it.

**C++:** `int add(int a, int b)`, flipped to `func add(a int, b int) int`.

**Go docs:** [Spec: Function declarations](https://go.dev/ref/spec#Function_declarations) · [Effective Go: Functions](https://go.dev/doc/effective_go#functions) · [Blog: Go's declaration syntax](https://go.dev/blog/declaration-syntax)

### Multiple and named results { #results data-keywords="multiple results return tuple named result bare return pair" }

```go
func divide(a, b int) (int, error) { // two results, in parentheses
	if b == 0 {
		return 0, errors.New("divide by zero")
	}
	return a / b, nil
}

q, err := divide(7, 2) // take both
_, err = divide(1, 0)  // ignore one with _

// Named results start at zero; a bare return returns them.
func split(sum int) (x, y int) {
	x = sum * 4 / 9
	y = sum - x
	return
}
```

By convention, an `error` comes last. Named results are mostly useful as
documentation, and with `defer` ([defer](#defer)).

**C++:** returning `std::pair` or `std::tuple`, unpacked with structured
bindings: `auto [q, err] = divide(7, 2);`.

**Go docs:** [Effective Go: Multiple return values](https://go.dev/doc/effective_go#multiple-returns) · [Effective Go: Named result parameters](https://go.dev/doc/effective_go#named-results)

### Variadic functions { #variadic data-keywords="... variadic args spread parameter pack ellipsis" }

```go
func sum(xs ...int) int { // xs is a []int inside
	total := 0
	for _, x := range xs {
		total += x
	}
	return total
}

sum(1, 2, 3)
nums := []int{4, 5}
sum(nums...) // spread a slice into the arguments
```

`...T` must be the last parameter. `[...]T{...}` in an array literal is a
different use of the dots: "count the elements for me".

**C++:** a parameter pack, or `std::initializer_list<int>`.

**Go docs:** [Spec: Passing arguments to ... parameters](https://go.dev/ref/spec#Passing_arguments_to_..._parameters)

### Functions as values { #function-values data-keywords="function type func value callback std::function pointer handler method value" }

```go
var op func(int, int) int // a variable of function type, nil for now
op = add                  // any function with that signature fits
fmt.Println(op(2, 3))

type Handler func(path string) error // a named function type

func apply(xs []int, f func(int) int) []int { // a function parameter
	out := make([]int, 0, len(xs))
	for _, x := range xs {
		out = append(out, f(x))
	}
	return out
}

save := ledger.Post // a method value: ledger is bound in
```

Written where a type goes, `func(int) error` is the type of every function
with that signature. Calling a nil function panics.

**C++:** `std::function<int(int, int)>`, or a function pointer.

**Go docs:** [Spec: Function types](https://go.dev/ref/spec#Function_types) · [Spec: Method values](https://go.dev/ref/spec#Method_values)

### Closures { #closures data-keywords="func literal lambda closure anonymous capture callback" }

```go
counter := 0
inc := func() int { // a function literal: func, params, result, body
	counter++       // captures counter by reference
	return counter
}
inc()
inc() // counter is 2

slices.SortFunc(xs, func(a, b int) int { return a - b })
```

A function literal is a function without a name, written right where it's
used. It captures the variables it uses by reference, and those variables
live as long as the closure does.

**C++:** a lambda with `[&]` capture, where captured locals are kept alive
for you.

**Go docs:** [Spec: Function literals](https://go.dev/ref/spec#Function_literals) · [A Tour of Go: Function closures](https://go.dev/tour/moretypes/25)

### `defer`, `panic` and `recover` { #defer data-keywords="defer panic recover cleanup raii finally destructor" }

```go
func copyFile(dst, src string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close() // runs when copyFile returns, however it returns

	out, err := os.Create(dst)
	if err != nil {
		return err // in.Close() still runs
	}
	defer out.Close() // deferred calls run last-in, first-out
	_, err = io.Copy(out, in)
	return err
}
```

- `defer f(x)` schedules the call for when the surrounding function returns.
  `x` is evaluated now. The call happens later.
- `panic(v)` stops normal execution, runs deferred calls, and crashes the
  program unless something recovers. It's for bugs and broken invariants,
  not bad input.
- `recover()`, called inside a deferred function, stops a panic and returns
  its value.

**C++:** a scope guard, which is RAII without writing a class. `panic` is
closer to `std::terminate` than to `throw`.

**Go docs:** [Spec: Defer statements](https://go.dev/ref/spec#Defer_statements) · [Spec: Handling panics](https://go.dev/ref/spec#Handling_panics) · [Blog: Defer, panic, and recover](https://go.dev/blog/defer-panic-and-recover)

## Part 4 · Your own types

### Declaring types { #typedecl data-keywords="type declaration named type underlying alias typedef using define new type" }

```go
type Amount int64          // a new type, built on int64

type Account struct {      // a new type, built on a struct
	ID      string
	Balance Amount
}

type Handler func(string) error // built on a function type

type Celsius = float64     // with =, an alias: just another name

func (a Amount) IsZero() bool { return a == 0 } // only named types get methods
```

`type Name Underlying` reads "Name is a new type made of Underlying". It's a
distinct type: an `Amount` won't mix with a plain `int64` without a
conversion, which is exactly why you'd define one. With `=` it's only an
alias.

**C++:** a strong typedef, which C++ lacks. `using Celsius = double;` is the
alias.

**Go docs:** [Spec: Type declarations](https://go.dev/ref/spec#Type_declarations)

### Structs { #structs data-keywords="struct type field member access anonymous struct empty struct struct{} comparison copy" }

```go
type Account struct {
	ID      string // field: name, then type
	Balance int64
	open    bool   // unexported field
}

var a Account      // every field is zero
a.ID = "acc_1"     // fields with a dot
b := a             // assignment copies the whole struct

point := struct{ X, Y int }{1, 2} // an anonymous struct type
done := make(chan struct{})       // struct{}: no fields, no memory
_, _, _ = b, point, done
```

Structs are plain data: no constructors, destructors or inheritance. When
setup needs work or checks, write a `NewAccount(...)` function. Otherwise
make the zero value useful.

**C++:** an aggregate `struct`. `struct{}` is an empty tag type that takes
no space.

**Go docs:** [Spec: Struct types](https://go.dev/ref/spec#Struct_types) · [A Tour of Go: Structs](https://go.dev/tour/moretypes/2)

### Composite literals { #literals data-keywords="composite literal initializer struct literal slice literal map literal {} brace trailing comma" }

```go
a := Account{ID: "acc_1", Balance: 100} // keyed: any order, missing fields zero
p := Point{1, 2}                        // positional: every field, in order
p2 := &Point{X: 3}                      // & gives a pointer to a new value

nums := []int{1, 2, 3}                  // slice
grid := [2][2]int{{1, 2}, {3, 4}}       // inner types can be left out
ages := map[string]int{
	"ana": 31,
	"bo":  28, // a trailing comma is required when } is on its own line
}
_, _, _, _, _, _ = a, p, p2, nums, grid, ages
```

`Type{...}` builds a value of any struct, array, slice or map type. Prefer
the keyed form for structs: it survives fields being added.

**C++:** aggregate and designated initialisers:
`Account{.id = "acc_1", .balance = 100}`.

**Go docs:** [Spec: Composite literals](https://go.dev/ref/spec#Composite_literals) · [Effective Go: Composite literals](https://go.dev/doc/effective_go#composite_literals)

### Pointers { #pointers data-keywords="pointer * & address dereference nil reference new arrow ->" }

```go
x := 10
p := &x        // & takes the address: p is a *int
*p = 20        // * follows it: x is now 20

func reset(n *int) { *n = 0 } // a pointer parameter can change the caller's value
reset(&x)

acct := &Account{ID: "ops"}   // pointer to a new struct
acct.Balance = 50             // no -> : the dot follows the pointer for you
var none *Account             // nil; using none.ID would panic
q := new(int)                 // pointer to a new zero int
_, _ = none, q
```

`*T` written as a type means "pointer to T". `*p` in an expression means
"what p points to". There's no pointer arithmetic and no `delete`.
Returning the address of a local is fine: the compiler moves it to the
heap, and the garbage collector frees it.

**C++:** `T*` without arithmetic, and `new` without `delete`. There are no
references: pass a pointer when the callee must change.

**Go docs:** [Spec: Pointer types](https://go.dev/ref/spec#Pointer_types) · [Spec: Address operators](https://go.dev/ref/spec#Address_operators) · [A Tour of Go: Pointers](https://go.dev/tour/moretypes/1)

### Methods { #methods data-keywords="method receiver this value pointer func (a T) member function call" }

```go
type Amount struct{ minor int64 }

// A value receiver: a gets a copy of the Amount.
func (a Amount) Minor() int64 { return a.minor }

// A pointer receiver: l points at the caller's Ledger and can change it.
func (l *Ledger) Post(e Entry) error {
	l.entries = append(l.entries, e)
	return nil
}

amt := Amount{minor: 500}
fmt.Println(amt.Minor()) // call with a dot
var l Ledger
l.Post(e)                // Go takes &l for you
```

A method is a function with a **receiver** in parentheses before its name.
Read `func (l *Ledger) Post(e Entry) error` as "method Post on *Ledger,
called l inside, takes an Entry, returns an error". The receiver is the
explicit `this`, and you choose its name (short, usually one letter).

- Use a pointer receiver when the method changes the value, or the struct is
  large. Keep one kind per type.
- Any named type can have methods, not just structs: `func (a Amount) ...`
  on `type Amount int64` works.

**C++:** a member function. `(a Amount)` acts like a `const` member called on
a copy, `(l *Ledger)` like a non-const member.

**Go docs:** [Spec: Method declarations](https://go.dev/ref/spec#Method_declarations) · [Effective Go: Pointers vs. values](https://go.dev/doc/effective_go#pointers_vs_values) · [Wiki: Method sets](https://go.dev/wiki/MethodSets)

### Embedding { #embedding data-keywords="embedding embed composition inheritance promoted field anonymous field" }

```go
type Timestamps struct {
	Created, Updated time.Time
}

func (t *Timestamps) Touch() { t.Updated = time.Now() }

type Payment struct {
	Timestamps // embedded: a field with no name, just a type
	ID string
}

var p Payment
p.Touch()              // promoted from Timestamps
fmt.Println(p.Created) // so are its fields
p.Timestamps.Touch()   // the long way still works

type ReadWriter interface { // interfaces embed interfaces
	io.Reader
	io.Writer
}
```

Embedding puts one type inside another and promotes its fields and methods.
It's composition, not inheritance: a `Payment` is not a `Timestamps`, and
can't be passed where one is expected.

**C++:** public inheritance used only for code reuse, without the "is-a".

**Go docs:** [Spec: Struct types](https://go.dev/ref/spec#Struct_types) · [Effective Go: Embedding](https://go.dev/doc/effective_go#embedding)

### Interfaces { #interfaces data-keywords="interface implements satisfy duck typing virtual abstract any Stringer" }

```go
type Store interface { // a set of method signatures
	Get(id string) (Account, error)
	Put(a Account) error
}

type memStore struct{ m map[string]Account }

func (s *memStore) Get(id string) (Account, error) { return s.m[id], nil }
func (s *memStore) Put(a Account) error            { s.m[a.ID] = a; return nil }

var s Store = &memStore{m: map[string]Account{}} // satisfied: no implements keyword
var _ Store = (*memStore)(nil)                   // compile-time check, a common idiom

var anything any = 42 // any (interface{}) holds a value of any type
```

A type satisfies an interface just by having its methods. So you define
small interfaces where they're used, not next to the types. An interface
value holds two things: the concrete type and a pointer to the value.

**C++:** an abstract base class you never inherit from, closer to a concept
checked at run time and dispatched through a vtable-like table.

**Go docs:** [Spec: Interface types](https://go.dev/ref/spec#Interface_types) · [Effective Go: Interfaces](https://go.dev/doc/effective_go#interfaces) · [A Tour of Go: Interfaces](https://go.dev/tour/methods/9)

### Type assertions and switches { #assertions data-keywords="type assertion x.(T) type switch .(type) dynamic_cast any_cast" }

```go
var v any = 42
n := v.(int)      // the int inside; panics if v holds something else
s, ok := v.(string) // "", false: the safe form never panics

switch x := v.(type) { // branch on the dynamic type
case int:
	fmt.Println("int", x+1)
case string, []byte:
	fmt.Println("text")
default:
	fmt.Println("something else")
}
_, _, _ = n, s, ok
```

An interface value remembers the concrete type inside it. `v.(T)` gets the
`T` out. A type switch branches on it.

**C++:** `dynamic_cast`, `std::any_cast`, or `std::visit` over a variant.

**Go docs:** [Spec: Type assertions](https://go.dev/ref/spec#Type_assertions) · [Spec: Type switches](https://go.dev/ref/spec#Type_switches)

### Generics { #generics data-keywords="generics type parameter [T any] comparable constraint ~ template instantiate" }

```go
// Type parameters in [ ] between the name and the parameters.
func Map[T, U any](xs []T, f func(T) U) []U {
	out := make([]U, 0, len(xs))
	for _, x := range xs {
		out = append(out, f(x))
	}
	return out
}

type Number interface { ~int | ~int64 | ~float64 } // a constraint

func Sum[N Number](xs []N) N {
	var total N
	for _, x := range xs {
		total += x
	}
	return total
}

type Set[T comparable] map[T]struct{} // generic types too

lengths := Map([]string{"go", "c++"}, func(s string) int { return len(s) }) // inferred
seen := Set[string]{}                                                      // explicit
```

- Each type parameter has a **constraint**: `any` (anything), `comparable`
  (works with `==` and as a map key), or an interface listing allowed types.
- `~int` means `int` or any type defined on it, like `type Amount int`.
- The compiler usually infers type arguments. Write them yourself as
  `Name[T]` when it can't.

**C++:** `template <typename T>` with concepts as constraints.

**Go docs:** [Spec: Type parameter declarations](https://go.dev/ref/spec#Type_parameter_declarations) · [Blog: An introduction to generics](https://go.dev/blog/intro-generics) · [Blog: When to use generics](https://go.dev/blog/when-generics)

### Struct tags { #tags data-keywords="struct tag json backtick reflection field annotation omitempty" }

```go
type Payment struct {
	ID     string `json:"id"`
	Amount int64  `json:"amount_minor"`
	Note   string `json:"note,omitempty"`
}
```

A tag is a raw string after a field's type. Libraries read it through
reflection: here `encoding/json` takes the JSON key from it.

**C++:** no equivalent. Closest to an attribute that a serialisation library
reads at run time.

**Go docs:** [Spec: Struct types](https://go.dev/ref/spec#Struct_types) · [encoding/json: Marshal](https://pkg.go.dev/encoding/json#Marshal)

## Part 5 · Collections

### Arrays { #arrays data-keywords="array [N] fixed size std::array" }

```go
var key [32]byte          // fixed size, part of the type
grid := [2][3]int{}       // all zero
days := [...]string{"mon", "tue"} // [...] counts for you: [2]string
copyOfKey := key          // copies all 32 bytes
_, _, _ = grid, days, copyOfKey
```

Arrays are values with their length in the type. You rarely use them
directly: slices are the everyday sequence.

**C++:** `std::array<T, N>`.

**Go docs:** [Spec: Array types](https://go.dev/ref/spec#Array_types)

### Slices { #slices data-keywords="slice [] append len cap make vector span s[a:b] slicing copy" }

```go
nums := []int{1, 2, 3}     // a slice literal
nums = append(nums, 4)     // may reallocate: always assign the result back
part := nums[1:3]          // [2 3]: elements 1 and 2, sharing nums' memory
head := nums[:2]           // from the start
tail := nums[2:]           // to the end
buf := make([]byte, 0, 64) // length 0, capacity 64
fmt.Println(len(nums), cap(buf))

clone := make([]int, len(nums))
copy(clone, nums)          // an independent copy
var none []int             // nil slice: len 0, append works
_, _, _, _, _ = part, head, tail, clone, none
```

A slice is three words: a pointer into an array, a length and a capacity.
`s[a:b]` makes a new slice over elements `a` to `b-1` without copying.
Copying a slice copies those three words, not the elements, so two slices can
see the same data. Day 2 shows the traps.

**C++:** `std::span<T>` that can also grow like a `std::vector`.

**Go docs:** [Spec: Slice types](https://go.dev/ref/spec#Slice_types) · [Spec: Slice expressions](https://go.dev/ref/spec#Slice_expressions) · [Blog: Arrays, slices (and strings)](https://go.dev/blog/slices-intro) · [Wiki: Slice tricks](https://go.dev/wiki/SliceTricks)

### Maps { #maps data-keywords="map hash dictionary unordered_map delete lookup iterate" }

```go
balances := map[string]int64{"alice": 100}
balances["bob"] = 50          // insert or update
v := balances["carol"]        // 0: a missing key reads as the zero value
delete(balances, "alice")
fmt.Println(len(balances))
for name, bal := range balances { // random order, on purpose
	fmt.Println(name, bal)
}
var none map[string]int       // nil map: reads work, writes panic
counts := make(map[string]int) // ready to write
_, _, _ = v, none, counts
```

Use [comma ok](#comma-ok) to tell a missing key from a stored zero.

**C++:** `std::unordered_map<K, V>`, passed around by reference.

**Go docs:** [Spec: Map types](https://go.dev/ref/spec#Map_types) · [Blog: Go maps in action](https://go.dev/blog/maps)

### The comma-ok idiom { #comma-ok data-keywords="comma ok , ok v, ok := present found map lookup assertion channel closed" }

```go
v, ok := balances["carol"] // ok is false if the key is missing
if !ok {
	fmt.Println("no such account")
}

s, ok := anything.(string) // did the type assertion match?
msg, ok := <-ch            // false once ch is closed and drained
_, _ = s, msg

if bal, ok := balances["bob"]; ok { // common: check and use in one if
	fmt.Println(bal)
}
```

Three operations can return a second boolean that says whether they worked:
map lookups, type assertions and channel receives. Calling it `ok` is the
convention.

**C++:** `map.find(k) != map.end()`, or `std::optional::has_value()`.

**Go docs:** [Effective Go: Maps](https://go.dev/doc/effective_go#maps) · [Spec: Index expressions](https://go.dev/ref/spec#Index_expressions)

### Built-in functions { #builtins data-keywords="builtin len cap make new append copy delete clear close min max panic recover" }

| Built-in | Does |
|---|---|
| `len(x)`, `cap(x)` | length of a string, array, slice, map or channel. Capacity |
| `make(T, n)` | a new slice, map or channel, with a length or capacity |
| `new(T)` | a pointer to a new zero `T` |
| `append(s, x...)` | adds to a slice and returns it |
| `copy(dst, src)` | copies slice elements, returns how many |
| `delete(m, k)` | deletes a map key |
| `clear(x)` | empties a map, or zeroes a slice's elements |
| `close(ch)` | closes a channel |
| `min(a, b...)`, `max(...)` | smallest, largest |
| `panic(v)`, `recover()` | see [defer](#defer) |

They need no import, and they're the only "generic" functions that existed
before Go had generics.

**C++:** `size()`, `capacity()`, `std::copy`, `erase`, `clear`, `std::min`.

**Go docs:** [builtin package](https://pkg.go.dev/builtin) · [Spec: Built-in functions](https://go.dev/ref/spec#Built-in_functions)

### Iterators { #iterators data-keywords="iterator iter.Seq yield range over func generator slices.Values maps.Keys" }

```go
// An iterator is a function that calls yield once per value.
func Countdown(n int) iter.Seq[int] {
	return func(yield func(int) bool) {
		for i := n; i > 0; i-- {
			if !yield(i) { // false: the loop stopped early, so stop too
				return
			}
		}
	}
}

for v := range Countdown(3) { // 3 2 1
	fmt.Println(v)
}
for k := range maps.Keys(balances) { // the standard library has many
	fmt.Println(k)
}
```

`iter.Seq[V]` is a function type: `func(yield func(V) bool)`. `range` over it
calls it with a `yield` that runs the loop body. `iter.Seq2[K, V]` yields
pairs.

**C++:** a C++20 range or a coroutine generator with `co_yield`.

**Go docs:** [iter package](https://pkg.go.dev/iter) · [Blog: Range over function types](https://go.dev/blog/range-functions)

## Part 6 · Control flow

### `if` and `switch` { #if-switch data-keywords="if else switch case default fallthrough condition init statement semicolon" }

```go
if balance < 0 {               // no parentheses, braces always
	fmt.Println("overdrawn")
} else if balance == 0 {
	fmt.Println("empty")
}

if err := save(); err != nil { // init statement; err exists only in this if/else
	return err
}

switch state {
case Pending, Authorized:      // several values in one case
	retry()
case Captured:
	done()                     // no break needed: cases never fall through
default:
	panic("unknown state")
}

switch {                       // no value: the first true case runs
case amount < 0:
	fmt.Println("negative")
case amount > limit:
	fmt.Println("over limit")
}
```

`fallthrough` at the end of a case continues into the next one, the rare
time you want it.

**C++:** `if (auto err = save(); err)` from C++17, and a `switch` where every
case ends in `break`.

**Go docs:** [Spec: If statements](https://go.dev/ref/spec#If_statements) · [Spec: Switch statements](https://go.dev/ref/spec#Switch_statements) · [Wiki: Switch](https://go.dev/wiki/Switch)

### Loops, `range` and labels { #loops data-keywords="for range while loop iterate break continue label goto forever" }

```go
for i := 0; i < 3; i++ { }      // classic three-part loop
for n > 0 { n-- }               // a while loop
for { break }                   // forever, until break or return
for i, v := range []string{"a", "b"} { _, _ = i, v } // index and a copy of the value
for _, v := range xs { _ = v }  // ignore the index
for i := range 10 { _ = i }     // 0 to 9

outer:                          // a label names the next statement
for _, row := range grid {
	for _, cell := range row {
		if cell < 0 {
			break outer         // leaves both loops
		}
	}
}
```

`for` is Go's only loop keyword. `range` walks slices, arrays, strings (by
rune), maps, channels, integers and [iterators](#iterators). Labels let
`break` and `continue` reach an outer loop, and also leave a `select` inside
a loop.

**C++:** `for`, `while` and range-based `for (auto v : xs)`, all spelled `for`.

**Go docs:** [Spec: For statements](https://go.dev/ref/spec#For_statements) · [Spec: For statements with range clause](https://go.dev/ref/spec#For_range) · [Spec: Labeled statements](https://go.dev/ref/spec#Labeled_statements)

## Part 7 · Errors

### Errors { #errors data-keywords="error err != nil errors.New fmt.Errorf %w wrap errors.Is errors.As AsType Join sentinel exception expected" }

```go
var ErrNotFound = errors.New("not found") // a sentinel: a value to compare with

type ParseError struct{ Input string }    // a custom error type
func (e *ParseError) Error() string { return "bad input: " + e.Input }

func load(id string) (Account, error) {
	a, err := store.Get(id)
	if err != nil {                        // check right after the call
		return Account{}, fmt.Errorf("load %s: %w", id, err) // wrap with context
	}
	return a, nil                          // nil means no error
}

_, err := load("acc_1")
if errors.Is(err, ErrNotFound) { /* a specific value, anywhere in the chain */ }
if pe, ok := errors.AsType[*ParseError](err); ok { _ = pe.Input } // a type
err = errors.Join(err1, err2)              // several errors as one
```

`error` is an interface with one method, `Error() string`. Functions return
it last. `nil` means success. You check it immediately, add context with
`%w`, and return it. Callers match with `errors.Is` (a value) or
`errors.AsType` (a type). Day 1 covers this in depth.

**C++:** `std::expected<T, E>`, checked every time. Exceptions are reserved
for `panic`, which you rarely use.

**Go docs:** [Blog: Error handling and Go](https://go.dev/blog/error-handling-and-go) · [Blog: Working with errors in Go 1.13](https://go.dev/blog/go1.13-errors) · [errors package](https://pkg.go.dev/errors)

## Part 8 · Concurrency

### Goroutines { #goroutines data-keywords="go goroutine thread concurrency async spawn WaitGroup" }

```go
package main

import (
	"fmt"
	"sync"
)

func main() {
	var wg sync.WaitGroup
	for i := range 3 {
		wg.Go(func() { // runs the function in its own goroutine
			fmt.Println("worker", i)
		})
	}
	wg.Wait() // blocks until all of them return

	go fmt.Println("fire and forget") // the go statement: may not finish before main returns
}
```

`go f(x)` starts `f` running concurrently and returns at once. Goroutines
start with a few KB of stack and the runtime schedules them onto OS threads,
so thousands are normal. When `main` returns the program exits, running
goroutines or not, so wait for the ones that matter.

**C++:** `std::jthread`, but cheap enough to start one per request.

**Go docs:** [Spec: Go statements](https://go.dev/ref/spec#Go_statements) · [Effective Go: Goroutines](https://go.dev/doc/effective_go#goroutines) · [sync.WaitGroup](https://pkg.go.dev/sync#WaitGroup)

### Channels and `select` { #channels data-keywords="chan channel <- send receive select close buffered queue direction" }

```go
jobs := make(chan int, 10) // a channel of int with room for 10
go func() {
	for i := range 3 {
		jobs <- i          // send: blocks while the buffer is full
	}
	close(jobs)            // no more values
}()
for j := range jobs {      // receive until closed
	fmt.Println(j)
}

func worker(in <-chan int, out chan<- string) {} // receive-only, send-only

select {                   // wait for whichever is ready first
case v := <-results:
	use(v)
case <-ctx.Done():
	return ctx.Err()
case <-time.After(time.Second):
	return errors.New("timeout")
}
```

A channel passes values between goroutines. `ch <- v` sends, `v := <-ch`
receives, and both block until the other side is ready (or the buffer has
room). `select` waits on several channel operations. A `default` case makes
it not wait at all.

**C++:** a thread-safe bounded queue built into the language, with `poll()`
across queues as `select`.

**Go docs:** [Spec: Channel types](https://go.dev/ref/spec#Channel_types) · [Spec: Select statements](https://go.dev/ref/spec#Select_statements) · [Effective Go: Channels](https://go.dev/doc/effective_go#channels)

### Mutexes { #mutex data-keywords="mutex lock unlock sync.Mutex RWMutex scoped_lock critical section" }

```go
type Counter struct {
	mu sync.Mutex // the zero value is an unlocked mutex
	n  map[string]int
}

func (c *Counter) Inc(key string) {
	c.mu.Lock()
	defer c.mu.Unlock() // unlocks when Inc returns
	c.n[key]++
}
```

- Lock, then `defer Unlock()` right away, is the standard shape.
- `sync.RWMutex` adds `RLock`/`RUnlock` for many readers at once.
- Never copy a struct that holds a mutex: use pointer receivers.
  `go vet` catches it.

**C++:** `std::mutex` with `std::scoped_lock lock(mu);`.

**Go docs:** [sync.Mutex](https://pkg.go.dev/sync#Mutex) · [Wiki: Mutex or channel?](https://go.dev/wiki/MutexOrChannel)

### Context { #context data-keywords="context ctx cancel deadline timeout stop_token Done Err WithTimeout Background" }

```go
func Fetch(ctx context.Context, url string) (string, error) { // ctx comes first
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	// ...
	_ = req
	return "", nil
}

ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
defer cancel() // always release it
body, err := Fetch(ctx, "https://example.com")

select {
case <-ctx.Done(): // closed when cancelled or past the deadline
	fmt.Println(ctx.Err())
default:
}
```

A `context.Context` carries a cancel signal and a deadline down a call chain.
By convention it's the first parameter, named `ctx`, of anything that can
block. Day 6 covers it.

**C++:** passing a `std::stop_token`, plus a deadline, to every blocking call.

**Go docs:** [context package](https://pkg.go.dev/context) · [Blog: Go Concurrency Patterns: Context](https://go.dev/blog/context)

## Part 9 · Packages, tools and tests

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

**Go docs:** [Spec: Blank identifier](https://go.dev/ref/spec#Blank_identifier) · [Effective Go: The blank identifier](https://go.dev/doc/effective_go#blank)

### `init` and `//go:` directives { #init data-keywords="init function //go:build build tag directive embed generate integration" }

```go
//go:build integration

// The line above is a build constraint: this file only compiles
// with go test -tags=integration. It must come before package.
package pgstore

var registry = map[string]int{}

func init() { // runs once, before main, when the package loads
	registry["default"] = 1
}
```

- `func init()` takes nothing and returns nothing. You never call it.
- A `//go:` comment (no space after `//`) is read by the toolchain:
  `//go:build` picks files to compile, `//go:embed` puts files into the
  binary, `//go:generate` records a code generation command.

**C++:** a static object's constructor, and `#if` around a whole file.

**Go docs:** [Spec: Package initialization](https://go.dev/ref/spec#Package_initialization) · [Effective Go: The init function](https://go.dev/doc/effective_go#init) · [cmd/go: Build constraints](https://pkg.go.dev/cmd/go#hdr-Build_constraints)

### Tests { #testing data-keywords="test testing go test TestXxx t.Errorf t.Fatalf t.Run table driven subtest benchmark fuzz _test.go" }

```go
// amount_test.go: test files end in _test.go.
package money_test // _test: an external package that sees only exported names

import (
	"testing"

	"example.com/payd/internal/money"
)

func TestAdd(t *testing.T) { // TestXxx(t *testing.T): go test finds it by name
	tests := []struct { // a table: one row per case
		name    string
		a, b    int64
		want    int64
		wantErr bool
	}{
		{"simple", 1, 2, 3, false},
		{"overflow", math.MaxInt64, 1, 0, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) { // a named subtest per row
			got, err := money.AddChecked(tt.a, tt.b)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr) // fail and stop
			}
			if got != tt.want {
				t.Errorf("got %d, want %d", got, tt.want) // fail and keep going
			}
		})
	}
}

func FuzzParse(f *testing.F) { // go test -fuzz=FuzzParse
	f.Add("USD 10.50")
	f.Fuzz(func(t *testing.T, s string) { _, _ = money.Parse(s) })
}

func BenchmarkAdd(b *testing.B) { // go test -bench=.
	for b.Loop() {
		money.AddChecked(1, 2)
	}
}
```

| Command | Runs |
|---|---|
| `go test ./...` | every test in every package |
| `go test -run TestAdd/overflow ./internal/money` | one subtest |
| `go test -race ./...` | with the race detector |
| `go test -v` | and prints each test's name |

**C++:** GoogleTest's `TEST`, `EXPECT_*` (`t.Errorf`) and `ASSERT_*`
(`t.Fatalf`), built into the toolchain.

**Go docs:** [testing package](https://pkg.go.dev/testing) · [Tutorial: Add a test](https://go.dev/doc/tutorial/add-a-test) · [Blog: Subtests](https://go.dev/blog/subtests) · [Wiki: Table-driven tests](https://go.dev/wiki/TableDrivenTests)

## What next

That's every piece of syntax the course uses. Day 1 puts it to work in your
own `payd` repo: modules, zero values and errors as values. When something
looks unfamiliar there, two things bring you back to the right section here.
One is the **New Go syntax on this page** list at the top of the day. The
other is the **Syntax** button on each code block.
