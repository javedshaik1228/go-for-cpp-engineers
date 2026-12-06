/*
 * Run buttons for Go code blocks. Every block that holds a whole program
 * (package main with func main or tests, see playground-core.js) gets a bar
 * with Run, Edit/Reset and "Open in Playground". Output appears under the
 * block. Ctrl+Enter (Cmd+Enter on macOS) runs while editing.
 */
(function () {
  "use strict";

  var Core = window.PlaygroundCore;
  if (!Core || window.__playgroundLoaded) return;
  window.__playgroundLoaded = true;

  var TIMEOUT_MS = 30000;

  function el(tag, cls, text) {
    var e = document.createElement(tag);
    if (cls) e.className = cls;
    if (text != null) e.textContent = text;
    return e;
  }

  function button(label, cls, title) {
    var b = el("button", "playground__btn " + cls, label);
    b.type = "button";
    if (title) b.title = title;
    return b;
  }

  // Material Design Icons (Apache 2.0): play, pencil, restore, open-in-new.
  var ICON_PLAY = "M8 5.14v14l11-7z";
  var ICON_EDIT = "M20.71 7.04c.39-.39.39-1.04 0-1.41l-2.34-2.34c-.37-.39-1.02-.39-1.41 0l-1.84 1.83 3.75 3.75M3 17.25V21h3.75L17.81 9.93l-3.75-3.75z";
  var ICON_RESET = "M13 3a9 9 0 0 0-9 9H1l3.89 3.89.07.14L9 12H6c0-3.87 3.13-7 7-7s7 3.13 7 7-3.13 7-7 7c-1.93 0-3.68-.79-4.94-2.06l-1.42 1.42A8.95 8.95 0 0 0 13 21a9 9 0 0 0 0-18";
  var ICON_OPEN = "M14 3v2h3.59l-9.83 9.83 1.41 1.41L19 6.41V10h2V3m-2 16H5V5h7V3H5a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h14a2 2 0 0 0 2-2v-7h-2z";

  function icon(d) {
    var ns = "http://www.w3.org/2000/svg";
    var svg = document.createElementNS(ns, "svg");
    svg.setAttribute("viewBox", "0 0 24 24");
    svg.setAttribute("aria-hidden", "true");
    svg.setAttribute("class", "playground__icon");
    var path = document.createElementNS(ns, "path");
    path.setAttribute("d", d);
    svg.append(path);
    return svg;
  }

  // The block's title is its path in the course repo; link it to the file.
  function linkFilename(block) {
    var name = block.querySelector(":scope > .filename");
    var repo = document.querySelector("a.md-source");
    if (!name || !repo || name.querySelector("a")) return;
    var path = name.textContent.trim();
    if (!/^[\w./-]+$/.test(path)) return;
    var a = el("a", "playground__source", path);
    a.href = repo.href.replace(/\/$/, "") + "/blob/main/" + path;
    a.target = "_blank";
    a.rel = "noopener";
    a.title = "Source in the course repo; make check builds and tests it";
    name.replaceChildren(a);
  }

  function sourceOf(block) {
    var code = block.querySelector("pre > code");
    return code ? code.textContent.replace(/\s+$/, "") + "\n" : "";
  }

  function post(url, body, contentType, signal) {
    return fetch(url, {
      method: "POST",
      headers: { "Content-Type": contentType },
      body: body,
      signal: signal,
    }).then(function (r) {
      if (!r.ok) throw new Error("The Playground answered HTTP " + r.status + ".");
      return r;
    });
  }

  function enhance(block) {
    if (block.dataset.playground) return;
    var original = sourceOf(block);
    if (!Core.isRunnable(original)) return;
    block.dataset.playground = "1";

    var pre = block.querySelector("pre");
    var editor = null;

    block.classList.add("playground-host");
    linkFilename(block);

    var bar = el("div", "playground");
    var run = button("Run", "playground__btn--run", "Run on the Go Playground (Ctrl+Enter while editing)");
    run.prepend(icon(ICON_PLAY));
    var edit = button("Edit", "playground__btn--edit", "Change the code and run your version");
    edit.prepend(icon(ICON_EDIT));
    var reset = button("Reset", "playground__btn--reset", "Back to the original code");
    reset.prepend(icon(ICON_RESET));
    var open = button("Go Playground", "playground__btn--open", "Share this code and open it on go.dev (Go 1.26)");
    open.append(icon(ICON_OPEN));
    var hint = el("span", "playground__hint", Core.isTest(original) ? "runs go test" : "Go 1.26");
    reset.hidden = true;
    bar.append(run, edit, reset, hint, open);

    var out = el("div", "playground__output");
    out.hidden = true;
    out.setAttribute("aria-live", "polite");

    block.append(bar, out);

    function current() {
      return editor ? editor.value : original;
    }

    function startEditing() {
      if (editor) {
        editor.focus();
        return;
      }
      editor = el("textarea", "playground__editor");
      editor.value = original;
      editor.spellcheck = false;
      editor.setAttribute("autocapitalize", "off");
      editor.setAttribute("aria-label", "Go code editor");
      editor.rows = Math.min(40, original.split("\n").length + 1);
      editor.addEventListener("keydown", function (e) {
        if (e.key === "Tab" && !e.shiftKey && !e.altKey && !e.ctrlKey && !e.metaKey) {
          e.preventDefault();
          var s = editor.selectionStart;
          editor.setRangeText("\t", s, editor.selectionEnd, "end");
        } else if (e.key === "Enter" && (e.ctrlKey || e.metaKey)) {
          e.preventDefault();
          doRun();
        }
      });
      pre.hidden = true;
      pre.after(editor);
      edit.hidden = true;
      reset.hidden = false;
      editor.focus();
    }

    function stopEditing() {
      if (!editor) return;
      editor.remove();
      editor = null;
      pre.hidden = false;
      edit.hidden = false;
      reset.hidden = true;
    }

    function show(result) {
      out.replaceChildren(el("div", "playground__label", "Output"));
      result.lines.forEach(function (l) {
        out.append(el("pre", "playground__line playground__line--" + l.kind, l.text));
      });
      out.append(el("div", "playground__status playground__status--" + (result.ok ? "ok" : "fail"), result.summary));
      out.hidden = false;
    }

    var inflight = null;
    function doRun() {
      if (inflight) inflight.abort();
      var ctl = new AbortController();
      inflight = ctl;
      var timer = setTimeout(function () { ctl.abort(); }, TIMEOUT_MS);
      run.disabled = true;
      run.classList.add("is-running");
      out.hidden = false;
      out.replaceChildren(el("div", "playground__label", "Output"), el("div", "playground__status playground__status--busy", "Compiling and running on the Go Playground…"));
      var form = new URLSearchParams(Core.compileForm(current()));
      post(Core.COMPILE_URL, form.toString(), "application/x-www-form-urlencoded", ctl.signal)
        .then(function (r) { return r.json(); })
        .then(function (json) { show(Core.parseResult(json)); })
        .catch(function (err) {
          var msg = err && err.name === "AbortError"
            ? "Timed out after " + TIMEOUT_MS / 1000 + " s."
            : "Couldn't reach the Go Playground (" + (err && err.message ? err.message : err) + "). Try “Open in Playground”.";
          show({ lines: [{ kind: "error", text: msg }], ok: false, summary: "Not run." });
        })
        .then(function () {
          clearTimeout(timer);
          if (inflight === ctl) inflight = null;
          run.disabled = false;
          run.classList.remove("is-running");
        });
    }

    function doOpen() {
      // Open the tab now, inside the click, so popup blockers allow it.
      var win = window.open("about:blank", "_blank");
      post(Core.SHARE_URL, current(), "text/plain; charset=utf-8")
        .then(function (r) { return r.text(); })
        .then(function (id) {
          var url = Core.shareURL(id.trim());
          if (win) win.location.href = url;
          else window.location.href = url;
        })
        .catch(function () {
          if (win) win.close();
          show({ lines: [{ kind: "error", text: "Couldn't share the code with the Go Playground." }], ok: false, summary: "Not opened." });
        });
    }

    run.addEventListener("click", doRun);
    edit.addEventListener("click", startEditing);
    reset.addEventListener("click", function () {
      stopEditing();
      out.hidden = true;
    });
    open.addEventListener("click", doOpen);
  }

  function refresh() {
    document.querySelectorAll(".md-typeset div.language-go.highlight").forEach(enhance);
  }

  if (window.document$ && typeof window.document$.subscribe === "function") {
    window.document$.subscribe(refresh);
  } else if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", refresh);
  } else {
    refresh();
  }
})();
