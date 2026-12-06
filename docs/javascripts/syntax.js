/*
 * Go syntax helper. Every Go code block gets a "Syntax" toggle: in a C++/Go
 * tab set it sits in the tab bar, otherwise in the block's corner. Turned on,
 * it underlines the Go-specific syntax in that snippet (hover, focus or tap
 * for what it means and the C++ equivalent) and lists it under the block.
 * The rules live in syntax-core.js.
 */
(function () {
  "use strict";

  var Core = window.GoSyntax;
  if (!Core || window.__goSyntaxLoaded) return;
  window.__goSyntaxLoaded = true;

  function el(tag, cls, text) {
    var e = document.createElement(tag);
    if (cls) e.className = cls;
    if (text != null) e.textContent = text;
    return e;
  }

  // Which Day 0 section explains each rule (javascripts/lookup.js opens it).
  var DAY0 = {
    package: "packages", import: "packages", method: "methods", generic: "generics",
    func: "functions", closure: "closures", results: "functions", "short-decl": "variables",
    var: "variables", const: "constants", iota: "constants", "type-decl": "structs",
    struct: "structs", interface: "interfaces", any: "interfaces", "err-check": "errors",
    nil: "variables", array: "arrays", slice: "slices", map: "maps", chan: "channels",
    arrow: "channels", go: "goroutines", defer: "defer", range: "loops", "for-ever": "loops",
    select: "channels", switch: "if-switch", "type-switch": "assertions", assert: "assertions",
    "addr-lit": "pointers", make: "slices", append: "slices", panic: "defer",
    variadic: "variadic", blank: "blank", tag: "tags",
  };

  // ---- Tooltip (one for the page) -------------------------------------------

  var tip = null, tipFor = null;

  function tipEl() {
    if (!tip) {
      tip = el("div", "gosyn-tip");
      tip.setAttribute("role", "tooltip");
      tip.id = "gosyn-tip";
      document.body.append(tip);
    }
    return tip;
  }

  function fill(box, rule) {
    box.replaceChildren(
      el("div", "gosyn-tip__title", rule.title),
      el("div", "gosyn-tip__go", rule.go),
      el("div", "gosyn-tip__cpp", "C++: " + rule.cpp)
    );
  }

  function showTip(mark) {
    var rule = Core.rule(mark.dataset.rule);
    if (!rule) return;
    var t = tipEl();
    fill(t, rule);
    t.classList.add("is-open");
    tipFor = mark;
    var r = mark.getBoundingClientRect();
    var w = t.offsetWidth, h = t.offsetHeight;
    var left = Math.max(8, Math.min(r.left, window.innerWidth - w - 8));
    var top = r.bottom + 8;
    if (top + h > window.innerHeight - 8) top = Math.max(8, r.top - h - 8);
    t.style.left = left + "px";
    t.style.top = top + "px";
  }

  function hideTip() {
    if (tip) tip.classList.remove("is-open");
    tipFor = null;
  }

  // ---- Marking a code block ------------------------------------------------------

  function tokenClass(node, code) {
    for (var p = node.parentNode; p && p !== code; p = p.parentNode) {
      if (p.classList && p.classList.length === 1 && Core.isMaskedClass(p.className)) return true;
    }
    return false;
  }

  // Wraps every match in <span class="gosyn" data-rule>, splitting text nodes
  // where a match crosses Pygments token boundaries. Returns the matches.
  function mark(code) {
    var nodes = [], raw = "", masked = "";
    var walk = document.createTreeWalker(code, NodeFilter.SHOW_TEXT);
    for (var n; (n = walk.nextNode());) {
      var text = n.nodeValue;
      nodes.push({ node: n, start: raw.length, end: raw.length + text.length });
      raw += text;
      masked += tokenClass(n, code) ? Core.mask(text) : text;
    }
    var matches = Core.find(raw, masked);
    if (!matches.length) return matches;

    var mi = 0;
    nodes.forEach(function (info) {
      while (mi < matches.length && matches[mi].end <= info.start) mi++;
      var pieces = [], pos = info.start, text = info.node.nodeValue;
      for (var j = mi; j < matches.length && matches[j].start < info.end; j++) {
        var m = matches[j];
        var s = Math.max(m.start, info.start), e = Math.min(m.end, info.end);
        if (s > pos) pieces.push(document.createTextNode(text.slice(pos - info.start, s - info.start)));
        var span = el("span", "gosyn", text.slice(s - info.start, e - info.start));
        span.dataset.rule = m.id;
        if (s === m.start) {
          span.tabIndex = 0;
          span.setAttribute("aria-describedby", "gosyn-tip");
        }
        pieces.push(span);
        pos = e;
      }
      if (!pieces.length) return;
      if (pos < info.end) pieces.push(document.createTextNode(text.slice(pos - info.start)));
      info.node.replaceWith.apply(info.node, pieces);
    });
    return matches;
  }

  function panelFor(block, matches) {
    var panel = el("div", "gosyn-panel");
    panel.append(el("div", "gosyn-panel__label", "Go syntax in this snippet"));
    var chips = el("div", "gosyn-panel__chips");
    var detail = el("div", "gosyn-panel__detail", "Hover or tap the underlined code, or pick one.");
    var active = null;
    Core.used(matches).forEach(function (rule) {
      var chip = el("button", "gosyn-chip", rule.title);
      chip.type = "button";
      chip.addEventListener("click", function () {
        if (active) active.classList.remove("is-active");
        block.querySelectorAll(".gosyn.is-lit").forEach(function (s) { s.classList.remove("is-lit"); });
        if (active === chip) { active = null; detail.textContent = "Hover or tap the underlined code, or pick one."; return; }
        active = chip;
        chip.classList.add("is-active");
        fill(detail, rule);
        if (window.GoLookup && DAY0[rule.id]) {
          var more = el("button", "gosyn-panel__more", "More in the syntax lookup");
          more.type = "button";
          more.addEventListener("click", function () { window.GoLookup.open(DAY0[rule.id]); });
          detail.append(more);
        }
        block.querySelectorAll('.gosyn[data-rule="' + rule.id + '"]').forEach(function (s) { s.classList.add("is-lit"); });
      });
      chips.append(chip);
    });
    panel.append(chips, detail);
    return panel;
  }

  // Turns the helper on or off for one .language-go block.
  function setBlock(block, on) {
    var code = block.querySelector("pre > code");
    if (!code) return;
    if (on && !block.__gosyn) {
      var matches = mark(code);
      block.__gosyn = { panel: panelFor(block, matches) };
      block.querySelector("pre").after(block.__gosyn.panel);
    }
    block.classList.toggle("gosyn-on", on);
    if (block.__gosyn) block.__gosyn.panel.hidden = !on;
    if (!on) hideTip();
  }

  function toggle(label) {
    var b = el("button", "gosyn-toggle", label);
    b.type = "button";
    b.setAttribute("aria-pressed", "false");
    return b;
  }

  function wire(btn, blocks, before) {
    btn.addEventListener("click", function () {
      var on = btn.getAttribute("aria-pressed") !== "true";
      btn.setAttribute("aria-pressed", String(on));
      if (on && before) before();
      blocks.forEach(function (b) { setBlock(b, on); });
    });
  }

  function refresh() {
    // Tab sets with a Go tab: the toggle sits in the tab bar.
    document.querySelectorAll(".md-typeset .tabbed-set").forEach(function (set) {
      if (set.dataset.gosyn) return;
      set.dataset.gosyn = "1";
      var blocks = Array.prototype.filter.call(set.querySelectorAll(".language-go.highlight"), function (b) {
        return b.closest(".tabbed-set") === set;
      });
      if (!blocks.length) return;
      blocks.forEach(function (b) { b.dataset.gosyn = "1"; });
      var labels = set.querySelector(":scope > .tabbed-labels");
      if (!labels) return;
      var btn = toggle("Go syntax");
      btn.classList.add("gosyn-toggle--tabs");
      // Switch to the Go tab when turning it on from the C++ tab.
      wire(btn, blocks, function () {
        var tab = blocks[0].closest(".tabbed-block");
        var idx = Array.prototype.indexOf.call(tab.parentNode.children, tab);
        var input = set.querySelectorAll(":scope > input")[idx];
        if (input && !input.checked) input.click();
      });
      labels.append(btn);
    });

    // Every other Go block: the toggle sits in the block's corner.
    document.querySelectorAll(".md-typeset .language-go.highlight").forEach(function (block) {
      if (block.dataset.gosyn) return;
      block.dataset.gosyn = "1";
      var pre = block.querySelector("pre");
      if (!pre) return;
      var btn = toggle("Syntax");
      btn.classList.add("gosyn-toggle--corner");
      wire(btn, [block]);
      pre.append(btn);
    });
  }

  document.addEventListener("mouseover", function (e) {
    var m = e.target.closest && e.target.closest(".gosyn-on .gosyn");
    if (m) showTip(m);
    else if (tipFor && !(e.target.closest && e.target.closest(".gosyn-tip"))) hideTip();
  });
  document.addEventListener("focusin", function (e) {
    if (e.target.matches && e.target.matches(".gosyn-on .gosyn")) showTip(e.target);
  });
  document.addEventListener("focusout", function (e) {
    if (e.target === tipFor) hideTip();
  });
  document.addEventListener("click", function (e) {
    var m = e.target.closest && e.target.closest(".gosyn-on .gosyn");
    if (m) { showTip(m); return; }
    if (!(e.target.closest && e.target.closest(".gosyn-tip"))) hideTip();
  });
  document.addEventListener("keydown", function (e) { if (e.key === "Escape") hideTip(); });
  window.addEventListener("scroll", hideTip, { passive: true });

  window.__goSyntaxRefresh = refresh;

  if (window.document$ && typeof window.document$.subscribe === "function") {
    window.document$.subscribe(refresh);
  } else if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", refresh);
  } else {
    refresh();
  }
})();
