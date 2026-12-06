"use strict";
// Unit tests for the Go Playground runner. Run: node --test tests/js/
const test = require("node:test");
const assert = require("node:assert/strict");
const Core = require("../../docs/javascripts/playground-core.js");

const MAIN = 'package main\n\nimport "fmt"\n\nfunc main() {\n\tfmt.Println("hi")\n}\n';
const TESTS = 'package main\n\nimport "testing"\n\nfunc TestAdd(t *testing.T) {}\n';

test("whole programs are runnable, fragments aren't", () => {
  assert.equal(Core.isRunnable(MAIN), true);
  assert.equal(Core.isRunnable(TESTS), true);
  assert.equal(Core.isRunnable("func Parse(s string) (Amount, error)"), false);
  assert.equal(Core.isRunnable("package money\n\nfunc main() {}\n"), false);
  assert.equal(Core.isRunnable("package main\n\nfunc helper() {}\n"), false);
});

test("a file with tests and no main runs as a test", () => {
  assert.equal(Core.isTest(TESTS), true);
  assert.equal(Core.isTest(MAIN), false);
});

test("the archive pins the language to Go 1.26", () => {
  const a = Core.archive(MAIN + "\n\n");
  assert.match(a, /^-- go\.mod --\nmodule play\n\ngo 1\.26\n-- prog\.go --\npackage main/);
  assert.ok(a.endsWith("}\n"));
  assert.equal(Core.compileForm(MAIN).version, "2");
});

test("share links open the exact Go 1.26 toolchain", () => {
  assert.equal(Core.shareURL("abc_12"), "https://go.dev/play/p/abc_12?v=goprev");
});

test("output events are merged per stream", () => {
  const r = Core.parseResult({
    Errors: "",
    Events: [
      { Message: "a", Kind: "stdout" },
      { Message: "b\n", Kind: "stdout" },
      { Message: "oops\n", Kind: "stderr" },
    ],
    Status: 0,
  });
  assert.deepEqual(r.lines, [
    { kind: "stdout", text: "ab\n" },
    { kind: "stderr", text: "oops\n" },
  ]);
  assert.equal(r.ok, true);
  assert.equal(r.summary, "Program exited.");
});

test("build errors, exit codes and failing tests are failures", () => {
  assert.equal(Core.parseResult({ Errors: "prog.go:3: undefined: x\n" }).summary, "Build failed.");
  assert.equal(Core.parseResult({ Events: [], Status: 2 }).ok, false);
  const t = Core.parseResult({ Events: [], Status: 1, IsTest: true, TestsFailed: 2 });
  assert.equal(t.ok, false);
  assert.equal(t.summary, "2 tests failed.");
  assert.equal(Core.parseResult({ Events: [], IsTest: true, TestsFailed: 0 }).summary, "All tests passed.");
  assert.equal(Core.parseResult(null).ok, false);
});

test("vet findings are shown", () => {
  const r = Core.parseResult({ Events: [], VetErrors: "prog.go:5: fmt.Printf format %d has arg of wrong type\n" });
  assert.equal(r.lines[0].kind, "error");
  assert.match(r.lines[0].text, /^go vet:/);
});
