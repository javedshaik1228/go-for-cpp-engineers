/*
 * Go Playground runner, the parts without a DOM: deciding which code blocks
 * can run, building the request, and turning the response into output lines.
 * The same file runs in the browser and under `node --test`.
 *
 * Programs run on the public Go Playground (play.golang.org/compile, which
 * allows cross-origin requests). That endpoint always uses the latest Go
 * release, so every program is sent with a go.mod that says `go 1.26`: the
 * compiler then rejects newer syntax and hides newer standard library
 * symbols, the same guarantee the course's go.mod files give. "Open in
 * Playground" shares the program and opens it on go.dev with ?v=goprev,
 * which runs the exact Go 1.26 toolchain.
 */
(function (root, factory) {
  if (typeof module === "object" && module.exports) {
    module.exports = factory();
  } else {
    root.PlaygroundCore = factory();
  }
})(typeof self !== "undefined" ? self : this, function () {
  "use strict";

  var COMPILE_URL = "https://play.golang.org/compile";
  var SHARE_URL = "https://play.golang.org/share";
  var LANGUAGE_VERSION = "1.26";

  var PACKAGE_MAIN = /^package main\s*$/m;
  var FUNC_MAIN = /^func main\(\)\s*\{/m;
  var FUNC_TEST = /^func (Test|Example|Benchmark|Fuzz)\w*\(/m;

  // A block runs when it's a whole program: package main plus either a main
  // function or tests. Fragments and signatures stay plain code.
  function isRunnable(code) {
    return PACKAGE_MAIN.test(code) && (FUNC_MAIN.test(code) || FUNC_TEST.test(code));
  }

  function isTest(code) {
    return !FUNC_MAIN.test(code) && FUNC_TEST.test(code);
  }

  // txtar archive: the Playground's multi-file format. The file is always
  // prog.go: the Playground itself renames a file that holds only tests to
  // prog_test.go and runs `go test`, while an archive with only a _test.go
  // file fails with "no non-test Go files".
  function archive(code) {
    var src = code.replace(/\s+$/, "") + "\n";
    return "-- go.mod --\nmodule play\n\ngo " + LANGUAGE_VERSION + "\n-- prog.go --\n" + src;
  }

  // Form fields for POST COMPILE_URL (application/x-www-form-urlencoded).
  function compileForm(code) {
    return { version: "2", body: archive(code), withVet: "true" };
  }

  function shareURL(id) {
    return "https://go.dev/play/p/" + encodeURIComponent(id) + "?v=goprev";
  }

  // Response JSON -> { lines: [{kind, text}], ok, summary }.
  // kind is "stdout", "stderr", "error" (compile or vet) or "system".
  function parseResult(res) {
    var lines = [];
    var ok = true;
    if (!res || typeof res !== "object") {
      return { lines: [{ kind: "error", text: "Unexpected response from the Playground." }], ok: false, summary: "error" };
    }
    if (res.Errors) {
      lines.push({ kind: "error", text: res.Errors.replace(/\s+$/, "") });
      return { lines: lines, ok: false, summary: "Build failed." };
    }
    (res.Events || []).forEach(function (e) {
      if (!e || typeof e.Message !== "string") return;
      lines.push({ kind: e.Kind === "stderr" ? "stderr" : "stdout", text: e.Message });
    });
    if (res.VetErrors) {
      lines.push({ kind: "error", text: "go vet:\n" + res.VetErrors.replace(/\s+$/, "") });
    }
    var status = typeof res.Status === "number" ? res.Status : 0;
    var summary;
    if (res.IsTest) {
      summary = res.TestsFailed ? res.TestsFailed + (res.TestsFailed === 1 ? " test failed." : " tests failed.") : "All tests passed.";
      ok = !res.TestsFailed && status === 0;
    } else if (status !== 0) {
      summary = "Program exited: status " + status + ".";
      ok = false;
    } else {
      summary = "Program exited.";
    }
    return { lines: joinLines(lines), ok: ok, summary: summary };
  }

  // Consecutive events of the same kind arrive split at arbitrary points;
  // merge them so the output reads as one stream.
  function joinLines(lines) {
    var out = [];
    lines.forEach(function (l) {
      var last = out[out.length - 1];
      if (last && last.kind === l.kind) last.text += l.text;
      else out.push({ kind: l.kind, text: l.text });
    });
    return out;
  }

  return {
    COMPILE_URL: COMPILE_URL,
    SHARE_URL: SHARE_URL,
    LANGUAGE_VERSION: LANGUAGE_VERSION,
    isRunnable: isRunnable,
    isTest: isTest,
    archive: archive,
    compileForm: compileForm,
    shareURL: shareURL,
    parseResult: parseResult,
  };
});
