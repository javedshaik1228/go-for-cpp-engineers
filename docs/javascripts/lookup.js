/*
 * Go syntax lookup. Replaces site-wide search: a bar in the header opens a
 * small canvas right under it that searches the Day 0 syntax sections and
 * shows the best match in place, so you never leave the page.
 * Ctrl+K (Cmd+K on macOS) opens it from anywhere; Esc closes it.
 *
 * The entries are Day 0's own h3 sections (plus "The shape of a Go
 * program"), fetched once from that page, so Day 0 stays the one source.
 * window.GoLookup.open(id) opens a given entry (the syntax helper uses it).
 */
(function () {
  "use strict";

  if (window.GoLookup) return;

  var isMac = /Mac|iPhone|iPad/.test(navigator.platform || navigator.userAgent);
  var entries = null, loading = null;
  var canvas, input, list, body, results = [], cursor = 0, current = null;

  function el(tag, cls, text) {
    var e = document.createElement(tag);
    if (cls) e.className = cls;
    if (text != null) e.textContent = text;
    return e;
  }

  // ---- Entries from the Day 0 page ----------------------------------------

  function day0Url() {
    var a = document.querySelector('a[href$="course/day-00/"], a[href$="day-00/"]');
    if (a) return a.href;
    var base = document.querySelector("link[rel=canonical]");
    return new URL("course/day-00/", base ? base.href.replace(/[^/]*$/, "") : location.href).href;
  }

  function clean(node) {
    node.querySelectorAll(".headerlink").forEach(function (a) { a.remove(); });
    node.querySelectorAll("[id]").forEach(function (n) { n.removeAttribute("id"); });
    node.querySelectorAll('a[href^="#__codelineno"]').forEach(function (a) { a.removeAttribute("href"); });
    if (node.id) node.removeAttribute("id");
    return node;
  }

  function parse(html, url) {
    var doc = new DOMParser().parseFromString(html, "text/html");
    var root = doc.querySelector(".md-content .md-typeset") || doc.body;
    var out = [];
    root.querySelectorAll("h2#shape, h3[id]").forEach(function (h) {
      var nodes = [];
      for (var n = h.nextElementSibling; n && !/^H[1-3]$/.test(n.tagName); n = n.nextElementSibling) {
        nodes.push(n);
      }
      var heading = clean(h.cloneNode(true));
      var title = heading.textContent.trim();
      var codeText = nodes.map(function (n) { return n.querySelector("code") ? n.textContent : ""; }).join("\n");
      out.push({
        id: h.id,
        title: title,
        keywords: (h.getAttribute("data-keywords") || "").toLowerCase().split(/\s+/).filter(Boolean),
        code: codeText.toLowerCase(),
        text: nodes.map(function (n) { return n.textContent; }).join(" ").toLowerCase(),
        nodes: nodes,
        url: url.replace(/#.*$/, "") + "#" + h.id,
      });
    });
    return out;
  }

  function load() {
    if (entries) return Promise.resolve(entries);
    if (!loading) {
      var url = day0Url();
      loading = fetch(url)
        .then(function (r) { if (!r.ok) throw new Error(r.status); return r.text(); })
        .then(function (html) { entries = parse(html, url); return entries; })
        .catch(function (e) { loading = null; throw e; });
    }
    return loading;
  }

  // ---- Search ------------------------------------------------------------------

  function score(e, q) {
    var t = e.title.toLowerCase(), s = 0;
    if (t === q) s += 200;
    else if (t.indexOf(q) === 0) s += 120;
    else if (t.indexOf(q) >= 0) s += 80;
    e.keywords.forEach(function (k) {
      if (k === q) s += 70;
      else if (k.indexOf(q) === 0) s += 30;
    });
    if (e.code.indexOf(q) >= 0) s += 15;
    if (e.text.indexOf(q) >= 0) s += 5;
    return s;
  }

  // The last few entries you opened, newest first, so an empty lookup shows
  // them before everything else.
  var RECENT_KEY = "gocourse.lookup.recent.v1", RECENT_MAX = 5, recentCount = 0;

  function recentIds() {
    try { return JSON.parse(window.localStorage.getItem(RECENT_KEY)) || []; } catch (_e) { return []; }
  }

  function remember(id) {
    var ids = [id].concat(recentIds().filter(function (x) { return x !== id; })).slice(0, RECENT_MAX);
    try { window.localStorage.setItem(RECENT_KEY, JSON.stringify(ids)); } catch (_e) { /* private mode */ }
  }

  function search(query) {
    var words = query.toLowerCase().trim().split(/\s+/).filter(Boolean);
    recentCount = 0;
    if (!words.length) {
      var recent = recentIds().map(function (id) {
        return entries.filter(function (e) { return e.id === id; })[0];
      }).filter(Boolean);
      recentCount = recent.length;
      return recent.concat(entries.filter(function (e) { return recent.indexOf(e) < 0; }));
    }
    return entries
      .map(function (e) {
        var total = 0;
        for (var i = 0; i < words.length; i++) {
          var s = score(e, words[i]);
          if (!s) return null;
          total += s;
        }
        return { e: e, s: total };
      })
      .filter(Boolean)
      .sort(function (a, b) { return b.s - a.s; })
      .map(function (r) { return r.e; });
  }

  // ---- Canvas ------------------------------------------------------------------

  function build() {
    canvas = el("aside", "lookup-canvas");
    canvas.setAttribute("aria-label", "Go syntax lookup");
    canvas.hidden = true;

    var head = el("div", "lookup-canvas__head");
    input = el("input", "lookup-canvas__input");
    input.type = "search";
    input.placeholder = "Look up Go syntax: slices, :=, defer, chan...";
    input.setAttribute("aria-label", "Look up Go syntax");
    input.setAttribute("aria-controls", "lookup-results");
    input.autocomplete = "off";
    input.spellcheck = false;
    var close = el("button", "lookup-canvas__close", "Close");
    close.type = "button";
    close.addEventListener("click", function () { hide(); });
    head.append(input, close);

    list = el("div", "lookup-canvas__results");
    list.id = "lookup-results";
    list.setAttribute("role", "listbox");
    body = el("div", "lookup-canvas__body md-typeset");

    canvas.append(head, list, body);
    document.body.append(canvas);

    input.addEventListener("input", update);
    input.addEventListener("keydown", function (ev) {
      if (ev.key === "ArrowDown" || ev.key === "ArrowUp") {
        ev.preventDefault();
        if (!results.length) return;
        cursor = (cursor + (ev.key === "ArrowDown" ? 1 : -1) + results.length) % results.length;
        renderList();
        show(results[cursor]);
      } else if (ev.key === "Enter" && results[cursor]) {
        ev.preventDefault();
        show(results[cursor]);
        body.focus();
      }
    });
  }

  function renderList() {
    list.replaceChildren();
    results.forEach(function (e, i) {
      if (recentCount && i === 0) list.append(el("span", "lookup-canvas__group", "Recent"));
      if (recentCount && i === recentCount) list.append(el("span", "lookup-canvas__group", "All"));
      var b = el("button", "lookup-chip" + (i === cursor ? " is-active" : ""), e.title);
      b.type = "button";
      b.setAttribute("role", "option");
      b.setAttribute("aria-selected", String(i === cursor));
      b.addEventListener("click", function () { cursor = i; renderList(); show(e); });
      list.append(b);
    });
    if (!results.length) list.append(el("div", "lookup-canvas__empty", "Nothing in Day 0 matches. Try a keyword like slice, error or goroutine."));
    var active = list.querySelector(".is-active");
    if (active) active.scrollIntoView({ block: "nearest", inline: "nearest" });
  }

  function show(e) {
    if (!e || current === e) return;
    current = e;
    remember(e.id);
    var h = el("h2", "lookup-canvas__title", e.title);
    var nodes = e.nodes.map(function (n) { return clean(n.cloneNode(true)); });
    var more = el("a", "lookup-canvas__more", "Open in Day 0");
    more.href = e.url;
    body.replaceChildren(h);
    nodes.forEach(function (n) { body.append(n); });
    body.append(more);
    body.scrollTop = 0;
    if (window.__goSyntaxRefresh) window.__goSyntaxRefresh();
    if (window.Illo && window.Illo.refresh) window.Illo.refresh();
  }

  function update() {
    if (!entries) return;
    results = search(input.value);
    cursor = 0;
    renderList();
    if (results.length && input.value.trim()) show(results[0]);
  }

  // Pin the canvas under the header bar, right-aligned to it.
  function place() {
    if (!canvas || canvas.hidden) return;
    var r = trigger ? trigger.getBoundingClientRect() : { bottom: 48, right: window.innerWidth - 16 };
    var w = canvas.offsetWidth;
    var right = Math.min(window.innerWidth - 16, Math.max(r.right, w + 16));
    canvas.style.top = Math.round(r.bottom + 8) + "px";
    canvas.style.left = Math.round(right - w) + "px";
  }

  function open(query, id) {
    if (!canvas) build();
    canvas.hidden = false;
    place();
    document.documentElement.classList.add("lookup-open");
    if (query != null) input.value = query;
    input.focus();
    input.select();
    body.tabIndex = -1;
    if (!entries) body.replaceChildren(el("p", "lookup-canvas__empty", "Loading Day 0..."));
    load().then(function () {
      results = search(input.value);
      cursor = 0;
      if (id) {
        var hit = entries.filter(function (e) { return e.id === id; })[0];
        if (hit) { cursor = Math.max(0, results.indexOf(hit)); current = null; renderList(); show(hit); return; }
      }
      renderList();
      if (!current) show(results[0]);
    }, function () {
      body.replaceChildren(el("p", "lookup-canvas__empty", "Couldn't load Day 0. Open it from the Course menu instead."));
    });
  }

  function hide(keepFocus) {
    if (!canvas || canvas.hidden) return;
    canvas.hidden = true;
    document.documentElement.classList.remove("lookup-open");
    if (trigger && keepFocus !== true) trigger.focus();
  }

  // ---- Header trigger ----------------------------------------------------------------

  var trigger = null;

  var ICON_SEARCH = "M9.5 3A6.5 6.5 0 0 1 16 9.5c0 1.61-.59 3.09-1.56 4.23l.27.27h.79l5 5-1.5 1.5-5-5v-.79l-.27-.27A6.52 6.52 0 0 1 9.5 16 6.5 6.5 0 0 1 3 9.5 6.5 6.5 0 0 1 9.5 3m0 2C7 5 5 7 5 9.5S7 14 9.5 14 14 12 14 9.5 12 5 9.5 5";

  function mountTrigger() {
    var header = document.querySelector(".md-header__inner");
    if (!header || header.querySelector(".lookup-trigger")) return;
    trigger = el("button", "lookup-trigger");
    trigger.type = "button";
    trigger.setAttribute("aria-label", "Look up Go syntax");
    var ns = "http://www.w3.org/2000/svg";
    var svg = document.createElementNS(ns, "svg");
    svg.setAttribute("viewBox", "0 0 24 24");
    svg.setAttribute("aria-hidden", "true");
    var path = document.createElementNS(ns, "path");
    path.setAttribute("d", ICON_SEARCH);
    svg.append(path);
    trigger.append(svg, el("span", "lookup-trigger__label", "Go syntax"), el("kbd", "lookup-trigger__kbd", isMac ? "⌘K" : "Ctrl K"));
    trigger.addEventListener("click", function () { open(); });
    var source = header.querySelector(".md-header__source");
    header.insertBefore(trigger, source);
  }

  document.addEventListener("keydown", function (ev) {
    if ((ev.ctrlKey || ev.metaKey) && !ev.altKey && ev.key.toLowerCase() === "k") {
      ev.preventDefault();
      if (canvas && !canvas.hidden && document.activeElement === input) hide();
      else open();
    } else if (ev.key === "Escape" && canvas && !canvas.hidden) {
      hide();
    }
  });

  // Links to a Day 0 section (the "New Go syntax" chips, inline references)
  // open it in the lookup card instead of leaving the page. Modified clicks
  // and links on Day 0 itself behave normally.
  document.addEventListener("click", function (ev) {
    if (ev.defaultPrevented || ev.button !== 0 || ev.metaKey || ev.ctrlKey || ev.shiftKey || ev.altKey) return;
    var a = ev.target.closest && ev.target.closest("a[href]");
    if (!a || (canvas && canvas.contains(a))) return;
    var u;
    try { u = new URL(a.href, location.href); } catch (_e) { return; }
    var day0 = /\/course\/day-00(?:\/|\/index\.html)?$/;
    if (u.origin !== location.origin || !day0.test(u.pathname) || u.hash.length < 2 || day0.test(location.pathname)) return;
    ev.preventDefault();
    ev.stopPropagation();
    open("", decodeURIComponent(u.hash.slice(1)));
  }, true);

  window.addEventListener("resize", place);
  document.addEventListener("pointerdown", function (ev) {
    if (!canvas || canvas.hidden) return;
    if (canvas.contains(ev.target) || (trigger && trigger.contains(ev.target))) return;
    if (ev.target.closest && ev.target.closest(".gosyn-panel__more")) return;
    hide(true);
  });

  window.GoLookup = { open: function (id) { open("", id); } };

  if (window.document$ && typeof window.document$.subscribe === "function") {
    window.document$.subscribe(mountTrigger);
  } else if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", mountTrigger);
  } else {
    mountTrigger();
  }
})();
