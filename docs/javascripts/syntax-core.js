/*
 * Go syntax helper, pure part: the rules and the matcher. syntax.js wires it
 * into the page; tests/js/syntax-core.test.js tests it in Node.
 *
 * Each rule finds one piece of Go syntax a C++ engineer may not recognise.
 * Patterns run on "masked" source: comments and string contents replaced by
 * spaces, so nothing inside them matches (unless a rule sets raw: true).
 * When a pattern has a capture group, only group 1 is highlighted.
 */
(function (root, factory) {
  var api = factory();
  if (typeof module === "object" && module.exports) module.exports = api;
  else root.GoSyntax = api;
})(typeof self !== "undefined" ? self : this, function () {
  "use strict";

  var RULES = [
    { id: "package", re: /^\s*(package)\s+\w+/m, title: "package clause",
      go: "Every file starts by naming its package. A package is a directory; all its files share one namespace.",
      cpp: "A namespace plus a library target, with no headers." },
    { id: "import", re: /\b(import)\b/, title: "import",
      go: "Brings in packages by path. You use them by their last path element: strings.Cut. Unused imports are a compile error.",
      cpp: "#include, but for compiled packages: no textual inclusion, no include guards." },
    { id: "method", re: /\bfunc\s*(\(\s*\w+\s+\*?\w+(?:\[[^\]]*\])?\s*\))\s*\w/, title: "method receiver",
      go: "The (r T) before the name makes this a method on T. r is the explicit this. A *T receiver can modify the value; a T receiver gets a copy.",
      cpp: "A member function. (a *Amount) is like a non-const member, (a Amount) like calling on a copy." },
    { id: "generic", re: /\b(?:func|type)\s+\w+(\[\s*\w+(?:\s*,\s*\w+)*\s+[^\]]+\])/, title: "type parameters",
      go: "[T any] declares type parameters. The word after each name is its constraint: any, comparable, or an interface.",
      cpp: "template <typename T>, with a concept as the constraint." },
    { id: "func", re: /\b(func)\s+\w+\s*[\[(]/, title: "function declaration",
      go: "func name(params) results. Types come after names, and the result type comes after the parameters.",
      cpp: "auto name(params) -> result." },
    { id: "closure", re: /(?:[=(,:{]|\bgo|\bdefer|\breturn)\s*(func)\s*\(/, title: "function literal",
      go: "An anonymous function. It captures the variables it uses by reference, and they live as long as the closure does.",
      cpp: "A lambda with [&] capture, where captured locals are kept alive for you." },
    { id: "results", re: /\)\s*(\([^()]*,[^()]*\))\s*\{/, title: "multiple results",
      go: "A function can return several values. The last one is usually an error.",
      cpp: "Returning std::pair or std::tuple, unpacked with structured bindings." },
    { id: "short-decl", re: /:=/, title: ":= short declaration",
      go: "Declares and initialises new variables, inferring their types. Only inside functions.",
      cpp: "auto x = expr;" },
    { id: "var", re: /\b(var)\b/, title: "var declaration",
      go: "Declares a variable with an explicit type. Without an initialiser it holds the type's zero value, never garbage.",
      cpp: "T x{}; value-initialised, never indeterminate." },
    { id: "const", re: /\b(const)\b/, title: "const",
      go: "Compile-time constants only. Untyped constants take the type their use needs.",
      cpp: "constexpr." },
    { id: "iota", re: /\biota\b/, title: "iota",
      go: "Counts 0, 1, 2... down a const block. The usual way to make an enum.",
      cpp: "The implicit numbering of an enum." },
    { id: "type-decl", re: /\btype\s+\w+/, title: "type declaration",
      go: "Defines a new named type with its own methods. type A B is a distinct type; type A = B is an alias.",
      cpp: "A strong typedef. using A = B is the alias form." },
    { id: "struct", re: /\bstruct\s*\{/, title: "struct",
      go: "A plain aggregate: fields only, no constructors, destructors or inheritance. Methods are declared outside it.",
      cpp: "A struct with only data members." },
    { id: "interface", re: /\binterface\s*\{/, title: "interface",
      go: "A set of methods. Any type that has them satisfies the interface automatically, with no implements keyword.",
      cpp: "An abstract base class you never inherit from, or a concept checked at run time." },
    { id: "any", re: /\bany\b/, title: "any",
      go: "Alias for interface{}: holds a value of any type, plus its dynamic type.",
      cpp: "std::any." },
    { id: "err-check", re: /\berr\s*!=\s*nil\b/, title: "err != nil",
      go: "Errors are ordinary return values. You check them right after the call and return them up, usually wrapped.",
      cpp: "Checking std::expected or an error code. Go has no exceptions for expected failures." },
    { id: "nil", re: /\bnil\b/, title: "nil",
      go: "The zero value of pointers, slices, maps, channels, functions and interfaces. A nil slice or map can still be read.",
      cpp: "nullptr, but also an empty vector or map." },
    { id: "array", re: /(\[(?:\d+|\.\.\.)\])(?=[\w*])/, title: "array type",
      go: "[N]T is a fixed-size array, a value: assigning it copies every element.",
      cpp: "std::array<T, N>." },
    { id: "slice", re: /(\[\])(?=[\w*\[(])/, title: "slice type",
      go: "[]T is a slice: a pointer, a length and a capacity over a backing array. Copying a slice shares the elements.",
      cpp: "std::span<T> that can also grow, like a vector." },
    { id: "map", re: /\b(map)\[/, title: "map type",
      go: "map[K]V is a hash map. Reading a missing key returns the zero value; writing to a nil map panics.",
      cpp: "std::unordered_map<K, V>, held by reference." },
    { id: "chan", re: /(<-\s*chan\b|\bchan\s*<-|\bchan\b)/, title: "channel type",
      go: "chan T passes values between goroutines. <-chan T can only receive, chan<- T only send.",
      cpp: "A thread-safe queue, optionally bounded, built into the language." },
    { id: "arrow", re: /<-/, title: "<- send and receive",
      go: "ch <- v sends v; v := <-ch receives. Both block until the other side is ready or the buffer has room.",
      cpp: "queue.push(v) and queue.pop() on a blocking queue." },
    { id: "go", re: /\b(go)\s+(?=[\w(])/, title: "go statement",
      go: "Runs the call in a new goroutine and returns at once. Goroutines are cheap: a few KB of stack each.",
      cpp: "std::jthread(f).detach(), but cheap enough to start thousands." },
    { id: "defer", re: /\bdefer\b/, title: "defer",
      go: "Runs the call when the surrounding function returns, last deferred first. Arguments are evaluated now.",
      cpp: "A scope guard: RAII without writing a class." },
    { id: "range", re: /\brange\b/, title: "range",
      go: "for i, v := range s loops over a slice, map, string, channel, integer or iterator. v is a copy of the element.",
      cpp: "for (auto v : s), with the index as well." },
    { id: "for-ever", re: /\b(for)\s*\{/, title: "for with no condition",
      go: "for is Go's only loop keyword. With no condition it loops forever.",
      cpp: "while (true)." },
    { id: "select", re: /\b(select)\s*\{/, title: "select",
      go: "Waits on several channel operations and runs the first one that is ready. A default case makes it non-blocking.",
      cpp: "No direct equivalent: like poll() over queues." },
    { id: "switch", re: /\bswitch\b/, title: "switch",
      go: "Cases don't fall through, so there's no break. A switch with no value is a tidy if/else chain.",
      cpp: "switch where every case ends in break." },
    { id: "type-switch", re: /\.\(\s*type\s*\)/, title: "type switch",
      go: "x.(type) inside a switch branches on the dynamic type stored in an interface.",
      cpp: "A chain of dynamic_cast, or std::visit." },
    { id: "assert", re: /\.\(\s*\*?[\w.]+(?:\[[^\]]*\])?\s*\)/, title: "type assertion",
      go: "x.(T) gets the T stored in interface x. v, ok := x.(T) reports failure instead of panicking.",
      cpp: "dynamic_cast<T*>(x), or std::any_cast." },
    { id: "addr-lit", re: /&[\w.]+\{/, title: "&T{...}",
      go: "Takes the address of a new composite value. Escape analysis decides whether it lives on the stack or the heap.",
      cpp: "new T{...}, but garbage-collected, with no delete." },
    { id: "make", re: /\b(make|new)\(/, title: "make and new",
      go: "make builds slices, maps and channels with a size. new(T) returns a pointer to a zeroed T.",
      cpp: "Constructing a vector with reserve(), or new T{}." },
    { id: "append", re: /\b(append)\(/, title: "append",
      go: "Adds elements and returns the slice, which may now point at a new array. Always assign the result back.",
      cpp: "push_back, which may reallocate, except you must store the returned slice." },
    { id: "panic", re: /\b(panic|recover)\(/, title: "panic and recover",
      go: "panic is for bugs and broken invariants, not bad input. recover, in a deferred function, stops one.",
      cpp: "throw and catch, kept for situations like std::terminate." },
    { id: "variadic", re: /\.\.\./, title: "... variadic",
      go: "xs ...T accepts any number of T as a slice. f(xs...) passes a slice's elements as the arguments.",
      cpp: "A parameter pack, or std::initializer_list." },
    { id: "blank", re: /\b_\b/, title: "_ blank identifier",
      go: "Discards a value. Go rejects unused variables and imports, so you name what you ignore with _.",
      cpp: "std::ignore, or [[maybe_unused]]." },
    { id: "tag", re: /`\w+:"[^"`]*"(?:\s+\w+:"[^"`]*")*`/, raw: true, title: "struct tag",
      go: "A string attached to a field, read by reflection. json:\"name\" sets the JSON key.",
      cpp: "No equivalent: like an attribute that libraries read at run time." },
  ];

  var BY_ID = {};
  RULES.forEach(function (r, i) {
    r.order = i;
    r.re = new RegExp(r.re.source, r.re.flags.replace(/[gd]/g, "") + "gd");
    BY_ID[r.id] = r;
  });

  // Pygments token classes for comments (c, c1, cm, ...) and strings (s, s2,
  // sb, dl, ...): their text is masked so rules can't match inside it.
  function isMaskedClass(cls) {
    return /^(?:c\w*|s\w*|dl)$/.test(cls || "");
  }

  function mask(text) {
    return text.replace(/[^\n]/g, " ");
  }

  // find returns non-overlapping matches {start, end, id}, sorted by start.
  // On overlap the earlier match wins, then the longer, then the earlier rule.
  function find(raw, masked) {
    if (masked == null) masked = raw;
    var all = [];
    RULES.forEach(function (rule) {
      var src = rule.raw ? raw : masked;
      rule.re.lastIndex = 0;
      var m;
      while ((m = rule.re.exec(src))) {
        var span = m.indices[1] || m.indices[0];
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

  return { RULES: RULES, rule: function (id) { return BY_ID[id]; }, find: find, used: used, mask: mask, isMaskedClass: isMaskedClass };
});
