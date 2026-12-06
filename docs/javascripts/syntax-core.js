/*
 * Go syntax helper, pure part: the rules, a tiny Go tokenizer and the
 * matcher. syntax.js wires it into the page, tools/new-syntax.js uses it to
 * list each day's new syntax, and tests/js/syntax-core.test.js tests it.
 *
 * Each rule finds one piece of Go syntax a C++ engineer may not recognise,
 * says what it means and what it's like in C++, names the Day 0 section that
 * teaches it, and links the official docs on go.dev.
 *
 * Rules match against one "view" of the source (rule.in): "code" (the
 * default) has comments and strings blanked out, "string" keeps only string
 * and rune literals, "comment" keeps only comments. Every view has the same
 * length as the source, so match positions line up. When a pattern has a
 * capture group, only group 1 is highlighted.
 */
(function (root, factory) {
  var api = factory();
  if (typeof module === "object" && module.exports) module.exports = api;
  else root.GoSyntax = api;
})(typeof self !== "undefined" ? self : this, function () {
  "use strict";

  var SPEC = "https://go.dev/ref/spec#";
  var EG = "https://go.dev/doc/effective_go#";
  var PKG = "https://pkg.go.dev/";

  function spec(anchor, label) { return [ "Spec: " + label, SPEC + anchor ]; }
  function eg(anchor, label) { return [ "Effective Go: " + label, EG + anchor ]; }

  var RULES = [
    // ---- Files, packages, tooling ----
    { id: "package", re: /^\s*(package)\s+\w+/m, title: "package clause", day0: "packages",
      go: "Every file starts by naming its package. A package is a directory; all its files share one namespace.",
      cpp: "A namespace plus a library target, with no headers.",
      docs: [spec("Package_clause", "Package clause"), ["How to write Go code", "https://go.dev/doc/code"]] },
    { id: "import", re: /\b(import)\b/, title: "import", day0: "packages",
      go: "Brings in packages by path. You use them by their last path element: strings.Cut. Unused imports are a compile error.",
      cpp: "#include, but for compiled packages: no textual inclusion, no include guards.",
      docs: [spec("Import_declarations", "Import declarations")] },
    { id: "directive", in: "comment", re: /\/\/go:\w+/, title: "//go: directive", day0: "init",
      go: "A comment the toolchain reads. //go:build picks which files to compile (build tags); //go:embed and //go:generate do what they say.",
      cpp: "#if defined(...) around a whole file, or a #pragma.",
      docs: [["cmd/go: Build constraints", PKG + "cmd/go#hdr-Build_constraints"]] },
    { id: "init-func", re: /\bfunc\s+(init)\s*\(\s*\)/, title: "func init()", day0: "init",
      go: "Runs automatically once, before main, when the package loads. A file can have several.",
      cpp: "A static object's constructor, with a defined order per package.",
      docs: [spec("Package_initialization", "Package initialization"), eg("init", "The init function")] },
    { id: "test-func", re: /\bfunc\s+((?:Test|Benchmark|Fuzz|Example)\w*)\s*\(/, title: "test function", day0: "testing",
      go: "go test runs every func TestXxx(t *testing.T) in *_test.go files. BenchmarkXxx(b *testing.B) and FuzzXxx(f *testing.F) work the same way.",
      cpp: "A TEST() macro from GoogleTest, built into the toolchain.",
      docs: [["testing package", PKG + "testing"], ["Tutorial: Add a test", "https://go.dev/doc/tutorial/add-a-test"]] },
    { id: "t-run", re: /\b(t\.Run)\(/, title: "t.Run subtest", day0: "testing",
      go: "Runs a named subtest, usually once per row of a test table. go test -run 'TestParse/negative' runs just one.",
      cpp: "TEST_P with a parameter list, or a loop of SCOPED_TRACE blocks.",
      docs: [["Blog: Subtests", "https://go.dev/blog/subtests"], ["Wiki: Table-driven tests", "https://go.dev/wiki/TableDrivenTests"]] },
    { id: "t-methods", re: /\bt\.(?:Errorf|Fatalf|Error|Fatal|Helper|Cleanup|Parallel|Skipf|Skip|Context|Logf|Log)\b/, title: "testing.T methods", day0: "testing",
      go: "t.Errorf reports a failure and keeps going; t.Fatalf reports and stops this test. t.Helper hides a helper from failure line numbers.",
      cpp: "EXPECT_* (keep going) versus ASSERT_* (stop).",
      docs: [["testing.T", PKG + "testing#T"]] },

    // ---- Declarations ----
    { id: "method", re: /\bfunc\s*(\(\s*\w+\s+\*?\w+(?:\[[^\]]*\])?\s*\))\s*\w/, title: "method receiver", day0: "methods",
      go: "The (r T) before the name makes this a method on T. r is the explicit this. A *T receiver can modify the value; a T receiver gets a copy.",
      cpp: "A member function. (a *Amount) is like a non-const member, (a Amount) like calling on a copy.",
      docs: [spec("Method_declarations", "Method declarations"), eg("pointers_vs_values", "Pointers vs. values")] },
    { id: "generic", re: /\b(?:func|type)\s+\w+(\[\s*\w+(?:\s*,\s*\w+)*\s+[^\]]+\])/, title: "type parameters", day0: "generics",
      go: "[T any] declares type parameters. The word after each name is its constraint: any, comparable, or an interface.",
      cpp: "template <typename T>, with a concept as the constraint.",
      docs: [spec("Type_parameter_declarations", "Type parameter declarations"), ["Blog: An introduction to generics", "https://go.dev/blog/intro-generics"]] },
    { id: "type-args", re: /\b[A-Z]\w*(\[\*?[\w.]+(?:\s*,\s*\*?[\w.\[\]]+)*\])(?=[({])/, title: "explicit type arguments", day0: "generics",
      go: "Name[T] picks the type parameter yourself, as in Set[int]{} or errors.AsType[*MyErr](err). Usually the compiler infers it.",
      cpp: "std::vector<int>, or f<int>(x).",
      docs: [spec("Instantiations", "Instantiations")] },
    { id: "func", re: /\b(func)\s+\w+\s*[\[(]/, title: "function declaration", day0: "functions",
      go: "func name(param Type, other Type) Result { ... }. Each parameter is name then type, and the result type comes after the parameters.",
      cpp: "auto name(Type param, Type other) -> Result { ... }.",
      docs: [spec("Function_declarations", "Function declarations"), ["Blog: Go's declaration syntax", "https://go.dev/blog/declaration-syntax"]] },
    { id: "closure", re: /(?:[=(,:{]|\bgo|\bdefer|\breturn)\s*(func)\s*\(/, title: "function literal", day0: "closures",
      go: "An anonymous function. It captures the variables it uses by reference, and they live as long as the closure does.",
      cpp: "A lambda with [&] capture, where captured locals are kept alive for you.",
      docs: [spec("Function_literals", "Function literals")] },
    { id: "functype", re: /(?:\btype[ \t]+\w+[ \t]+|\b[a-z]\w*[ \t]+|\[\]|\bmap\[[^\]]*\]|\bchan[ \t]+)(func)\s*\(/, title: "function type", day0: "function-values",
      go: "func(int) error, written where a type goes, is the type of functions with that signature. Functions are values you can store and pass.",
      cpp: "std::function<error(int)>, or a function pointer type.",
      docs: [spec("Function_types", "Function types")] },
    { id: "results", re: /\)\s*(\([^()]*,[^()]*\))\s*\{/, title: "multiple results", day0: "results",
      go: "A function can return several values, listed in parentheses after the parameters. The last one is usually an error. Names here are named results.",
      cpp: "Returning std::pair or std::tuple, unpacked with structured bindings.",
      docs: [eg("multiple-returns", "Multiple return values"), eg("named-results", "Named result parameters")] },
    { id: "short-decl", re: /:=/, title: ":= short declaration", day0: "variables",
      go: "Declares and initialises new variables, inferring their types. Only inside functions. Plain = assigns to variables that already exist.",
      cpp: "auto x = expr;",
      docs: [spec("Short_variable_declarations", "Short variable declarations")] },
    { id: "var", re: /\b(var)\b/, title: "var declaration", day0: "variables",
      go: "var name Type = value. The name comes first, then the type. Without a value the variable holds the type's zero value, never garbage.",
      cpp: "Type name{}; value-initialised, never indeterminate.",
      docs: [spec("Variable_declarations", "Variable declarations"), spec("The_zero_value", "The zero value")] },
    { id: "const", re: /\b(const)\b/, title: "const", day0: "constants",
      go: "Compile-time constants only. Untyped constants take the type their use needs.",
      cpp: "constexpr.",
      docs: [spec("Constant_declarations", "Constant declarations"), ["Blog: Constants", "https://go.dev/blog/constants"]] },
    { id: "iota", re: /\biota\b/, title: "iota", day0: "constants",
      go: "Counts 0, 1, 2... down a const block. The usual way to make an enum.",
      cpp: "The implicit numbering of an enum.",
      docs: [spec("Iota", "Iota"), ["Wiki: Iota", "https://go.dev/wiki/Iota"]] },
    { id: "type-decl", re: /\btype\s+\w+/, title: "type declaration", day0: "typedecl",
      go: "type Name Underlying defines a new named type with its own methods. type A B is a distinct type; type A = B is an alias.",
      cpp: "A strong typedef. using A = B is the alias form.",
      docs: [spec("Type_declarations", "Type declarations")] },
    { id: "empty-struct", re: /\bstruct\{\}/, title: "struct{}", day0: "structs",
      go: "A struct with no fields. It takes no memory, so chan struct{} and map[K]struct{} carry signals and sets.",
      cpp: "An empty tag type, without the 1-byte minimum size.",
      docs: [spec("Struct_types", "Struct types")] },
    { id: "struct", re: /\bstruct\s*\{/, title: "struct", day0: "structs",
      go: "A plain aggregate: fields only, no constructors, destructors or inheritance. Methods are declared outside it.",
      cpp: "A struct with only data members.",
      docs: [spec("Struct_types", "Struct types")] },
    { id: "interface", re: /\binterface\s*\{/, title: "interface", day0: "interfaces",
      go: "A set of methods. Any type that has them satisfies the interface automatically, with no implements keyword.",
      cpp: "An abstract base class you never inherit from, or a concept checked at run time.",
      docs: [spec("Interface_types", "Interface types"), eg("interfaces", "Interfaces")] },
    { id: "any", re: /\bany\b/, title: "any", day0: "interfaces",
      go: "Alias for interface{}: holds a value of any type, plus its dynamic type.",
      cpp: "std::any.",
      docs: [["builtin: any", PKG + "builtin#any"]] },
    { id: "comparable", re: /\bcomparable\b/, title: "comparable", day0: "generics",
      go: "A constraint for type parameters whose values can be compared with == and used as map keys.",
      cpp: "std::equality_comparable.",
      docs: [["builtin: comparable", PKG + "builtin#comparable"]] },
    { id: "tilde", re: /~(?=[A-Za-z_])/, title: "~T type set", day0: "generics",
      go: "In a constraint, ~int means int or any type defined on int, like type Amount int.",
      cpp: "A concept that accepts a type and its strong typedefs.",
      docs: [spec("General_interfaces", "General interfaces")] },

    // ---- Errors ----
    { id: "err-check", re: /\berr\s*!=\s*nil\b/, title: "err != nil", day0: "errors",
      go: "Errors are ordinary return values. You check them right after the call and return them up, usually wrapped.",
      cpp: "Checking std::expected or an error code. Go has no exceptions for expected failures.",
      docs: [["Blog: Error handling and Go", "https://go.dev/blog/error-handling-and-go"], eg("errors", "Errors")] },
    { id: "errors-pkg", re: /\b(errors\.(?:Is|AsType|As|Join|New|Unwrap))\b/, title: "errors.Is, As, Join", day0: "errors",
      go: "errors.Is matches a specific error value anywhere in a wrapped chain; errors.As and AsType match a type; errors.Join combines errors.",
      cpp: "Walking a std::nested_exception chain, comparing codes or dynamic_cast-ing.",
      docs: [["errors package", PKG + "errors"], ["Blog: Working with errors in Go 1.13", "https://go.dev/blog/go1.13-errors"]] },
    { id: "nil", re: /\bnil\b/, title: "nil", day0: "variables",
      go: "The zero value of pointers, slices, maps, channels, functions and interfaces. A nil slice or map can still be read.",
      cpp: "nullptr, but also an empty vector or map.",
      docs: [spec("The_zero_value", "The zero value")] },

    // ---- Collections ----
    { id: "array", re: /(\[(?:\d+|\.\.\.)\])(?=[\w*])/, title: "array type", day0: "arrays",
      go: "[N]T is a fixed-size array, a value: assigning it copies every element.",
      cpp: "std::array<T, N>.",
      docs: [spec("Array_types", "Array types")] },
    { id: "slice", re: /(\[\])(?=[\w*\[(])/, title: "slice type", day0: "slices",
      go: "[]T is a slice: a pointer, a length and a capacity over a backing array. Copying a slice shares the elements.",
      cpp: "std::span<T> that can also grow, like a vector.",
      docs: [spec("Slice_types", "Slice types"), ["Blog: Arrays, slices (and strings)", "https://go.dev/blog/slices-intro"], ["Wiki: Slice tricks", "https://go.dev/wiki/SliceTricks"]] },
    { id: "slice-expr", re: /\b\w+(\[[^\[\]\n]*:[^\[\]\n]*\])/, title: "s[a:b] slicing", day0: "slices",
      go: "s[a:b] is a new slice over elements a to b-1 of s, sharing its memory. Either end can be left out; s[a:b:c] also caps the capacity.",
      cpp: "std::span::subspan, with no copy.",
      docs: [spec("Slice_expressions", "Slice expressions")] },
    { id: "map", re: /\b(map)\[/, title: "map type", day0: "maps",
      go: "map[K]V is a hash map. Reading a missing key returns the zero value; writing to a nil map panics.",
      cpp: "std::unordered_map<K, V>, held by reference.",
      docs: [spec("Map_types", "Map types"), ["Blog: Go maps in action", "https://go.dev/blog/maps"]] },
    { id: "comma-ok", re: /\b\w+\s*,\s*(ok)\s*:?=/, title: "v, ok := comma ok", day0: "comma-ok",
      go: "A second boolean result that says whether it worked: a map key was present, a type assertion matched, a channel wasn't closed.",
      cpp: "map.find() != end(), or a std::optional's has_value().",
      docs: [eg("maps", "Maps"), spec("Index_expressions", "Index expressions")] },
    { id: "make", re: /\b(make|new)\(/, title: "make and new", day0: "builtins",
      go: "make builds slices, maps and channels, with a length or capacity. new(T) returns a pointer to a zeroed T.",
      cpp: "Constructing a vector with reserve(), or new T{}.",
      docs: [spec("Making_slices_maps_and_channels", "Making slices, maps and channels"), eg("allocation_make", "Allocation with make")] },
    { id: "append", re: /\b(append)\(/, title: "append", day0: "slices",
      go: "Adds elements and returns the slice, which may now point at a new array. Always assign the result back.",
      cpp: "push_back, which may reallocate, except you must store the returned slice.",
      docs: [spec("Appending_and_copying_slices", "Appending and copying slices")] },
    { id: "builtins", re: /\b(len|cap|copy|delete|close|clear|min|max)\(/, title: "built-in functions", day0: "builtins",
      go: "Functions that need no import: len, cap, copy, delete (from a map), close (a channel), clear, min and max.",
      cpp: "size(), capacity(), std::copy, erase, std::min and std::max.",
      docs: [["builtin package", PKG + "builtin"], spec("Built-in_functions", "Built-in functions")] },
    { id: "iter", re: /\biter\.Seq2?\b/, title: "iter.Seq iterator", day0: "iterators",
      go: "iter.Seq[V] is a function you can range over: for v := range seq. It calls yield for each value.",
      cpp: "A C++20 range or generator.",
      docs: [["iter package", PKG + "iter"], ["Blog: Range over function types", "https://go.dev/blog/range-functions"]] },
    { id: "yield", re: /\b(yield)\(/, title: "yield", day0: "iterators",
      go: "The callback an iterator calls for each value. It returns false when the loop stopped early, and the iterator must then return.",
      cpp: "co_yield in a generator.",
      docs: [["Blog: Range over function types", "https://go.dev/blog/range-functions"]] },

    // ---- Concurrency ----
    { id: "chan", re: /(<-\s*chan\b|\bchan\s*<-|\bchan\b)/, title: "channel type", day0: "channels",
      go: "chan T passes values between goroutines. <-chan T can only receive, chan<- T only send.",
      cpp: "A thread-safe queue, optionally bounded, built into the language.",
      docs: [spec("Channel_types", "Channel types"), eg("channels", "Channels")] },
    { id: "arrow", re: /<-/, title: "<- send and receive", day0: "channels",
      go: "ch <- v sends v; v := <-ch receives. Both block until the other side is ready or the buffer has room.",
      cpp: "queue.push(v) and queue.pop() on a blocking queue.",
      docs: [spec("Send_statements", "Send statements"), spec("Receive_operator", "Receive operator")] },
    { id: "go", re: /\b(go)\s+(?=[\w(])/, title: "go statement", day0: "goroutines",
      go: "Runs the call in a new goroutine and returns at once. Goroutines are cheap: a few KB of stack each.",
      cpp: "std::jthread(f).detach(), but cheap enough to start thousands.",
      docs: [spec("Go_statements", "Go statements"), eg("goroutines", "Goroutines")] },
    { id: "select", re: /\b(select)\s*\{/, title: "select", day0: "channels",
      go: "Waits on several channel operations and runs the first one that is ready. A default case makes it non-blocking.",
      cpp: "No direct equivalent: like poll() over queues.",
      docs: [spec("Select_statements", "Select statements")] },
    { id: "mutex", re: /\b\w+\.((?:R)?(?:Lock|Unlock))\(\)/, title: "mutex Lock and Unlock", day0: "mutex",
      go: "mu.Lock() then defer mu.Unlock() guards the rest of the function. The zero sync.Mutex is ready to use.",
      cpp: "std::scoped_lock lock(mu);",
      docs: [["sync.Mutex", PKG + "sync#Mutex"], ["Wiki: Mutex or channel?", "https://go.dev/wiki/MutexOrChannel"]] },
    { id: "ctx", re: /\bctx\s+(context\.Context)\b/, title: "ctx context.Context", day0: "context",
      go: "By convention the first parameter of anything that can block. It carries a deadline and a cancel signal down the call chain.",
      cpp: "Passing a std::stop_token (plus a deadline) to every blocking call.",
      docs: [["context package", PKG + "context"], ["Blog: Go Concurrency Patterns: Context", "https://go.dev/blog/context"]] },

    // ---- Control flow ----
    { id: "defer", re: /\bdefer\b/, title: "defer", day0: "defer",
      go: "Runs the call when the surrounding function returns, last deferred first. Arguments are evaluated now.",
      cpp: "A scope guard: RAII without writing a class.",
      docs: [spec("Defer_statements", "Defer statements"), ["Blog: Defer, panic, and recover", "https://go.dev/blog/defer-panic-and-recover"]] },
    { id: "range", re: /\brange\b/, title: "range", day0: "loops",
      go: "for i, v := range s loops over a slice, map, string, channel, integer or iterator. v is a copy of the element.",
      cpp: "for (auto v : s), with the index as well.",
      docs: [spec("For_range", "For statements with range clause"), ["Wiki: Range", "https://go.dev/wiki/Range"]] },
    { id: "for-ever", re: /\b(for)\s*\{/, title: "for with no condition", day0: "loops",
      go: "for is Go's only loop keyword. With no condition it loops forever.",
      cpp: "while (true).",
      docs: [spec("For_statements", "For statements")] },
    { id: "label", re: /^\s*(?!default\b|case\b)([A-Za-z_]\w*):\s*$|\b(?:break|continue|goto)\s+([A-Za-z_]\w*)/m, title: "labels", day0: "loops",
      go: "A label names a loop so break Label or continue Label can reach an outer loop from inside an inner one or a select.",
      cpp: "goto, used only to leave nested loops.",
      docs: [spec("Labeled_statements", "Labeled statements")] },
    { id: "switch", re: /\bswitch\b/, title: "switch", day0: "if-switch",
      go: "Cases don't fall through, so there's no break. A switch with no value is a tidy if/else chain.",
      cpp: "switch where every case ends in break.",
      docs: [spec("Switch_statements", "Switch statements"), ["Wiki: Switch", "https://go.dev/wiki/Switch"]] },
    { id: "fallthrough", re: /\bfallthrough\b/, title: "fallthrough", day0: "if-switch",
      go: "Explicitly continues into the next case of a switch, the one thing C++ does by default.",
      cpp: "A case without break.",
      docs: [spec("Fallthrough_statements", "Fallthrough statements")] },
    { id: "if-init", re: /\b(?:if|switch)\s[^{\n]*?(;)/, title: "if x := f(); cond", day0: "if-switch",
      go: "An if or switch can start with a short statement, ended by a semicolon. Variables declared there exist only inside the if and its else.",
      cpp: "if (auto x = f(); cond) from C++17.",
      docs: [spec("If_statements", "If statements")] },
    { id: "type-switch", re: /\.\(\s*type\s*\)/, title: "type switch", day0: "assertions",
      go: "x.(type) inside a switch branches on the dynamic type stored in an interface.",
      cpp: "A chain of dynamic_cast, or std::visit.",
      docs: [spec("Type_switches", "Type switches"), eg("type_switch", "Type switch")] },
    { id: "assert", re: /\.\(\s*\*?[\w.]+(?:\[[^\]]*\])?\s*\)/, title: "type assertion", day0: "assertions",
      go: "x.(T) gets the T stored in interface x. v, ok := x.(T) reports failure instead of panicking.",
      cpp: "dynamic_cast<T*>(x), or std::any_cast.",
      docs: [spec("Type_assertions", "Type assertions")] },
    { id: "panic", re: /\b(panic|recover)\(/, title: "panic and recover", day0: "defer",
      go: "panic is for bugs and broken invariants, not bad input. recover, in a deferred function, stops one.",
      cpp: "throw and catch, kept for situations like std::terminate.",
      docs: [spec("Handling_panics", "Handling panics"), eg("panic", "Panic")] },

    // ---- Values and operators ----
    { id: "addr-lit", re: /&[\w.]+(?:\[[^\]]*\])?\{/, title: "&T{...}", day0: "pointers",
      go: "Takes the address of a new composite value. Escape analysis decides whether it lives on the stack or the heap.",
      cpp: "new T{...}, but garbage-collected, with no delete.",
      docs: [spec("Composite_literals", "Composite literals"), spec("Address_operators", "Address operators")] },
    { id: "address", re: /(?:^|[^&\w)\]"'])(&)(?=[A-Za-z_(])/m, title: "&x address of", day0: "pointers",
      go: "&x is a pointer to x. Taking the address of a local is fine: it moves to the heap if it needs to outlive the function.",
      cpp: "&x, minus dangling pointers.",
      docs: [spec("Address_operators", "Address operators")] },
    { id: "pointer", re: /(?:^|[\s(,\[\]=:{])(\*)(?=[A-Za-z_(\[])/m, title: "*T pointer", day0: "pointers",
      go: "*T written as a type is a pointer to T. *p in an expression reads or writes what p points to. There's no pointer arithmetic.",
      cpp: "T* and *p.",
      docs: [spec("Pointer_types", "Pointer types")] },
    { id: "composite", re: /(?:\b[A-Za-z_][\w.]*|\])\{/, title: "composite literal", day0: "literals",
      go: "Type{...} builds a value: Point{X: 1, Y: 2} for structs, []int{1, 2} for slices, map[string]int{\"a\": 1} for maps. Fields you leave out are zero.",
      cpp: "Aggregate and designated initialisers: Point{.x = 1, .y = 2}.",
      docs: [spec("Composite_literals", "Composite literals"), eg("composite_literals", "Composite literals")] },
    { id: "conversion", re: /\b(u?int(?:8|16|32|64)?|float(?:32|64)|string|byte|rune)\(/, title: "type conversion", day0: "conversions",
      go: "T(x) converts x to type T. Go never converts numbers implicitly, not even int32 to int64.",
      cpp: "static_cast<T>(x), required everywhere.",
      docs: [spec("Conversions", "Conversions")] },
    { id: "incdec", re: /\w(\+\+|--)/, title: "x++ statement", day0: "operators",
      go: "x++ and x-- are statements, not expressions: no y = x++, and no ++x.",
      cpp: "x++ used only on its own line.",
      docs: [spec("IncDec_statements", "IncDec statements")] },
    { id: "variadic", re: /\.\.\./, title: "... variadic", day0: "variadic",
      go: "xs ...T accepts any number of T as a slice. f(xs...) passes a slice's elements as the arguments.",
      cpp: "A parameter pack, or std::initializer_list.",
      docs: [spec("Passing_arguments_to_..._parameters", "Passing arguments to ... parameters")] },
    { id: "blank", re: /\b_\b/, title: "_ blank identifier", day0: "blank",
      go: "Discards a value. Go rejects unused variables and imports, so you name what you ignore with _.",
      cpp: "std::ignore, or [[maybe_unused]].",
      docs: [spec("Blank_identifier", "Blank identifier"), eg("blank", "The blank identifier")] },

    // ---- Inside string literals ----
    { id: "tag", in: "string", re: /`\w+:"[^"`]*"(?:\s+\w+:"[^"`]*")*`/, title: "struct tag", day0: "tags",
      go: "A string attached to a field, read by reflection. json:\"name\" sets the JSON key.",
      cpp: "No equivalent: like an attribute that libraries read at run time.",
      docs: [spec("Tag", "Struct tags"), ["encoding/json: Marshal", PKG + "encoding/json#Marshal"]] },
    { id: "raw-string", in: "string", re: /`[^`]*`/, title: "`raw string`", day0: "strings",
      go: "Backquotes make a raw string: no escapes, and it can span lines. Handy for regexps, SQL and JSON.",
      cpp: "R\"(raw string)\".",
      docs: [spec("String_literals", "String literals")] },
    { id: "rune-lit", in: "string", re: /'(?:\\.|[^'\\\n])+'/, title: "'x' rune literal", day0: "strings",
      go: "Single quotes make a rune: one Unicode code point, an int32. Strings use double quotes.",
      cpp: "char32_t, like U'x'.",
      docs: [spec("Rune_literals", "Rune literals"), ["Blog: Strings, bytes, runes and characters", "https://go.dev/blog/strings"]] },
    { id: "fmt-verb", in: "string", re: /%[-+# 0]*(?:\d+|\*)?(?:\.(?:\d+|\*))?[vTtbcdoOqxXUeEfFgGspw]/, title: "fmt verbs: %v %d %s %w", day0: "printing",
      go: "Placeholders for fmt.Printf and fmt.Errorf: %v any value, %+v with field names, %d integer, %s string, %q quoted, %T the type, %w wraps an error.",
      cpp: "std::format placeholders, or printf with type-safe arguments.",
      docs: [["fmt: Printing", PKG + "fmt#hdr-Printing"]] },
  ];

  var BY_ID = {};
  RULES.forEach(function (r, i) {
    r.order = i;
    r.in = r.in || "code";
    r.re = new RegExp(r.re.source, r.re.flags.replace(/[gd]/g, "") + "gd");
    BY_ID[r.id] = r;
  });

  // ---- Tokenizer ------------------------------------------------------------

  // views splits Go source into three same-length strings: code (comments
  // and literals blanked), string literals only, and comments only.
  // Newlines are kept everywhere so line-anchored patterns still work.
  function views(src) {
    var code = [], strs = [], coms = [];
    function blank(t) { return t.replace(/[^\n]/g, " "); }
    function push(kind, t) {
      var b = blank(t);
      code.push(kind === "c" ? t : b);
      strs.push(kind === "s" ? t : b);
      coms.push(kind === "m" ? t : b);
    }
    var i = 0, n = src.length, j;
    while (i < n) {
      var ch = src[i];
      if (ch === "/" && src[i + 1] === "/") {
        j = src.indexOf("\n", i);
        if (j < 0) j = n;
        push("m", src.slice(i, j));
      } else if (ch === "/" && src[i + 1] === "*") {
        j = src.indexOf("*/", i + 2);
        j = j < 0 ? n : j + 2;
        push("m", src.slice(i, j));
      } else if (ch === '"' || ch === "'") {
        j = i + 1;
        while (j < n && src[j] !== ch && src[j] !== "\n") j += src[j] === "\\" ? 2 : 1;
        j = Math.min(n, src[j] === ch ? j + 1 : j);
        push("s", src.slice(i, j));
      } else if (ch === "`") {
        j = src.indexOf("`", i + 1);
        j = j < 0 ? n : j + 1;
        push("s", src.slice(i, j));
      } else {
        j = i + 1;
        while (j < n && "/\"'`".indexOf(src[j]) < 0) j++;
        push("c", src.slice(i, j));
      }
      i = j;
    }
    return { code: code.join(""), string: strs.join(""), comment: coms.join("") };
  }

  // ---- Matching ---------------------------------------------------------------

  // find returns non-overlapping matches {start, end, id} in src, sorted by
  // start. On overlap the earlier match wins, then the longer, then the
  // earlier rule.
  function find(src) {
    var v = views(src);
    var all = [];
    RULES.forEach(function (rule) {
      var text = v[rule.in];
      rule.re.lastIndex = 0;
      var m;
      while ((m = rule.re.exec(text))) {
        var span = null;
        for (var g = 1; g < m.length && !span; g++) if (m.indices[g]) span = m.indices[g];
        span = span || m.indices[0];
        if (span[1] > span[0]) all.push({ start: span[0], end: span[1], id: rule.id, order: rule.order });
        if (m[0].length === 0) rule.re.lastIndex++;
      }
    });
    all.sort(function (a, b) {
      return a.start - b.start || (b.end - b.start) - (a.end - a.start) || a.order - b.order;
    });
    var out = [], until = -1;
    all.forEach(function (m) {
      if (m.start >= until) {
        out.push({ start: m.start, end: m.end, id: m.id });
        until = m.end;
      }
    });
    return out;
  }

  // used lists the rules found, in order of first appearance.
  function used(matches) {
    var seen = {}, list = [];
    matches.forEach(function (m) {
      if (!seen[m.id]) { seen[m.id] = true; list.push(BY_ID[m.id]); }
    });
    return list;
  }

  return { RULES: RULES, rule: function (id) { return BY_ID[id]; }, find: find, used: used, views: views };
});
