"use strict";

// The rules behind the Go syntax helper (docs/javascripts/syntax-core.js).
const test = require("node:test");
const assert = require("node:assert/strict");
const S = require("../../docs/javascripts/syntax-core.js");

function ids(src, masked) {
  return S.find(src, masked).map((m) => m.id + ":" + src.slice(m.start, m.end));
}

test("every rule has a title, a Go line and a C++ line", () => {
  const seen = new Set();
  for (const r of S.RULES) {
    assert.ok(r.title && r.go && r.cpp, r.id);
    assert.ok(!seen.has(r.id), "duplicate id " + r.id);
    seen.add(r.id);
  }
});

test("method receivers, results and error checks", () => {
  const src = "func (a *Amount) Add(b Amount) (Amount, error) {\n\tif err != nil {\n";
  assert.deepEqual(ids(src), [
    "method:(a *Amount)",
    "results:(Amount, error)",
    "err-check:err != nil",
  ]);
});

test("plain functions, generics and closures", () => {
  assert.deepEqual(ids("func Map[T any, U any](xs []T) {"), [
    "func:func",
    "generic:[T any, U any]",
    "slice:[]",
  ]);
  assert.deepEqual(ids("go func() {"), ["go:go", "closure:func"]);
  assert.deepEqual(ids("defer func() {"), ["defer:defer", "closure:func"]);
});

test("declarations and composite types", () => {
  assert.deepEqual(ids("x := make(map[string][]int)"), [
    "short-decl::=",
    "make:make",
    "map:map",
    "slice:[]",
  ]);
  assert.deepEqual(ids("var buf [64]byte"), ["var:var", "array:[64]"]);
  assert.deepEqual(ids("p := &Account{}"), ["short-decl::=", "addr-lit:&Account{"]);
});

test("channels: a typed direction wins over the bare arrow", () => {
  assert.deepEqual(ids("func f(in <-chan int, out chan<- int) {"), [
    "func:func",
    "chan:<-chan",
    "chan:chan<-",
  ]);
  assert.deepEqual(ids("v := <-ch"), ["short-decl::=", "arrow:<-"]);
});

test("type switch beats type assertion; blank identifier", () => {
  assert.deepEqual(ids("switch v := x.(type) {"), ["switch:switch", "short-decl::=", "type-switch:.(type)"]);
  assert.deepEqual(ids("for _, v := range xs {"), ["blank:_", "short-decl::=", "range:range"]);
  assert.deepEqual(ids("s, ok := x.(fmt.Stringer)"), ["short-decl::=", "assert:.(fmt.Stringer)"]);
});

test("masked comments and strings never match, struct tags still do", () => {
  const src = 'x := "map[k]v" // defer this\nName string `json:"name"`';
  const masked = 'x := ' + S.mask('"map[k]v"') + " " + S.mask("// defer this") + "\nName string " + S.mask('`json:"name"`');
  assert.equal(masked.length, src.length);
  assert.deepEqual(ids(src, masked), ["short-decl::=", 'tag:`json:"name"`']);
});

test("used lists rules once, in order of appearance", () => {
  const m = S.find("a := 1\nb := 2\ndefer f()");
  assert.deepEqual(S.used(m).map((r) => r.id), ["short-decl", "defer"]);
});

test("Pygments comment and string classes are masked", () => {
  for (const c of ["c1", "cm", "s", "s2", "sb", "dl"]) assert.ok(S.isMaskedClass(c), c);
  for (const c of ["k", "kd", "nx", "o", "p", "kt"]) assert.ok(!S.isMaskedClass(c), c);
});
