"use strict";

// The rules behind the Go syntax helper (docs/javascripts/syntax-core.js)
// and the per-day "New Go syntax" lists (tools/new-syntax.js).
const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("fs");
const path = require("path");
const S = require("../../docs/javascripts/syntax-core.js");
const NewSyntax = require("../../tools/new-syntax.js");

const DAY0 = fs.readFileSync(path.join(__dirname, "../../docs/course/day-00.md"), "utf8");

function ids(src) {
  return S.find(src).map((m) => m.id + ":" + src.slice(m.start, m.end));
}

test("every rule explains itself, links go.dev, and has a Day 0 section", () => {
  const seen = new Set();
  for (const r of S.RULES) {
    assert.ok(r.title && r.go && r.cpp, r.id);
    assert.ok(!seen.has(r.id), "duplicate id " + r.id);
    seen.add(r.id);
    assert.ok(r.docs.length > 0, r.id + " has no docs");
    for (const [label, url] of r.docs) {
      assert.ok(label, r.id);
      assert.match(url, /^https:\/\/(go\.dev|pkg\.go\.dev)\//, r.id + " " + url);
    }
    assert.ok(new RegExp("\\{ #" + r.day0 + "[ }]").test(DAY0), r.id + ": Day 0 has no #" + r.day0);
  }
});

test("views split code, strings and comments, keeping positions", () => {
  const src = 'x := "a//b" // note\ny := `raw` + \'r\' /* c */';
  const v = S.views(src);
  for (const k of ["code", "string", "comment"]) assert.equal(v[k].length, src.length, k);
  assert.equal(v.code.trim().replace(/\s+/g, " "), "x := y := +");
  assert.match(v.string, /"a\/\/b"/);
  assert.match(v.string, /`raw`/);
  assert.match(v.comment, /\/\/ note/);
  assert.match(v.comment, /\/\* c \*\//);
  assert.equal(v.code.split("\n").length, 2);
});

test("method receivers, results and error checks", () => {
  const src = "func (a *Amount) Add(b Amount) (Amount, error) {\n\tif err != nil {\n";
  assert.deepEqual(ids(src), [
    "method:(a *Amount)",
    "results:(Amount, error)",
    "err-check:err != nil",
  ]);
});

test("functions, generics, closures and function types", () => {
  assert.deepEqual(ids("func Map[T any, U any](xs []T) {"), [
    "func:func",
    "generic:[T any, U any]",
    "slice:[]",
  ]);
  assert.deepEqual(ids("go func() {"), ["go:go", "closure:func"]);
  assert.deepEqual(ids("defer func() {"), ["defer:defer", "closure:func"]);
  assert.deepEqual(ids("var op func(int) error"), ["var:var", "functype:func"]);
  assert.deepEqual(ids("type Handler func(string) error"), ["type-decl:type Handler", "functype:func"]);
  // A method declared on the line after another declaration is not a function type.
  assert.deepEqual(ids("func (c Currency) A() int\nfunc (c Currency) B() int"), [
    "method:(c Currency)",
    "method:(c Currency)",
  ]);
});

test("declarations, literals and pointers", () => {
  assert.deepEqual(ids("x := make(map[string][]int)"), ["short-decl::=", "make:make", "map:map", "slice:[]"]);
  assert.deepEqual(ids("var buf [64]byte"), ["var:var", "array:[64]"]);
  assert.deepEqual(ids("p := &Account{}"), ["short-decl::=", "addr-lit:&Account{"]);
  assert.deepEqual(ids("a := Account{ID: 1}"), ["short-decl::=", "composite:Account{"]);
  assert.deepEqual(ids("func reset(n *int) { *n = 0 }"), ["func:func", "pointer:*", "pointer:*"]);
  assert.deepEqual(ids("reset(&x)"), ["address:&"]);
  assert.deepEqual(ids("if a && b {"), []);
  assert.deepEqual(ids("n := int64(small)"), ["short-decl::=", "conversion:int64"]);
});

test("channels: a typed direction wins over the bare arrow", () => {
  assert.deepEqual(ids("func f(in <-chan int, out chan<- int) {"), ["func:func", "chan:<-chan", "chan:chan<-"]);
  assert.deepEqual(ids("v := <-ch"), ["short-decl::=", "arrow:<-"]);
});

test("switches, assertions, comma ok and the blank identifier", () => {
  assert.deepEqual(ids("switch v := x.(type) {"), ["switch:switch", "short-decl::=", "type-switch:.(type)"]);
  assert.deepEqual(ids("for _, v := range xs {"), ["blank:_", "short-decl::=", "range:range"]);
  assert.deepEqual(ids("s, ok := x.(fmt.Stringer)"), ["comma-ok:ok", "short-decl::=", "assert:.(fmt.Stringer)"]);
  assert.deepEqual(ids("if err := f(); err != nil {"), ["short-decl::=", "if-init:;", "err-check:err != nil"]);
});

test("labels, but not switch cases", () => {
  assert.deepEqual(ids("outer:\nfor {\n\tbreak outer\n}"), ["label:outer", "for-ever:for", "label:outer"]);
  assert.deepEqual(ids("switch x {\ndefault:\n}"), ["switch:switch"]);
});

test("strings and comments: only their own rules match inside them", () => {
  const src = 'x := "map[k]v %d" // defer this\nName string `json:"name"`\nr := \'x\'\n//go:build integration';
  assert.deepEqual(ids(src), [
    "short-decl::=",
    "fmt-verb:%d",
    'tag:`json:"name"`',
    "short-decl::=",
    "rune-lit:'x'",
    "directive://go:build",
  ]);
});

test("tests: names, subtests and helpers", () => {
  assert.deepEqual(ids("func TestAdd(t *testing.T) {\n\tt.Run(name, func(t *testing.T) {\n\t\tt.Fatalf(\"x\")"), [
    "func:func",
    "test-func:TestAdd",
    "pointer:*",
    "t-run:t.Run",
    "closure:func",
    "pointer:*",
    "t-methods:t.Fatalf",
  ]);
});

test("used lists rules once, in order of appearance", () => {
  const m = S.find("a := 1\nb := 2\ndefer f()");
  assert.deepEqual(S.used(m).map((r) => r.id), ["short-decl", "defer"]);
});

test("the New Go syntax lists on the day pages are up to date", () => {
  const dir = path.join(__dirname, "../../docs/course");
  for (const { file, rules } of NewSyntax.firsts()) {
    const md = fs.readFileSync(file, "utf8").replace(/\r\n/g, "\n");
    assert.equal(NewSyntax.withBlock(md, NewSyntax.render(rules)), md, path.relative(dir, file) + " is stale: run node tools/new-syntax.js");
  }
});

test("goSources resolves --8<-- includes inside go fences", () => {
  const md = '    ```go\n    --8<-- "solutions/day01/internal/money/amount.go"\n    ```\n';
  const [src] = NewSyntax.goSources(md);
  assert.match(src, /package money/);
});
