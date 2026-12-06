/* Illustrations toolkit. Pages ask for a drawing with
 *
 *   <div class="illo" data-illo="NAME"></div>
 *
 * and the day files in javascripts/illustrations/ register a function for
 * each NAME with Illo.register. This file holds what they share: SVG
 * helpers, a few drawn props (shelves of boxes, people, laptops, boxes,
 * arrows), and three containers: a captioned figure, a step-through with a
 * code panel, and a comic strip.
 *
 * Every metaphor keeps the real names in small print, so the picture never
 * replaces the vocabulary.
 */
(function () {
  "use strict";
  if (typeof window === "undefined") return;

  // ---- SVG helpers ---------------------------------------------------------

  function esc(t) {
    return String(t).replace(/&/g, "&amp;").replace(/</g, "&lt;")
      .replace(/>/g, "&gt;").replace(/"/g, "&quot;");
  }

  function svg(w, h, label, body, cls) {
    return '<svg class="illo__svg' + (cls ? " " + cls : "") + '" viewBox="0 0 ' + w + " " + h +
      '" role="img" aria-label="' + esc(label) + '" xmlns="http://www.w3.org/2000/svg">' + body + "</svg>";
  }

  function text(x, y, t, cls, anchor) {
    return '<text x="' + x + '" y="' + y + '" class="' + (cls || "") + '"' +
      (anchor ? ' text-anchor="' + anchor + '"' : "") + ">" + esc(t) + "</text>";
  }

  // A labelled box. o = { tone, text, sub, cls, rx, dashed, solid }
  function box(x, y, w, h, o) {
    o = o || {};
    var g = '<g class="illo-tone-' + (o.tone || "muted") + (o.cls ? " " + o.cls : "") + '">';
    g += '<rect class="illo-box' + (o.dashed ? " illo-box--dashed" : "") + (o.solid ? " illo-box--solid" : "") +
      '" x="' + x + '" y="' + y + '" width="' + w + '" height="' + h + '" rx="' + (o.rx == null ? 8 : o.rx) + '"/>';
    var cy = y + h / 2 + (o.sub ? -2 : 5);
    if (o.text != null) g += text(x + w / 2, cy, o.text, "illo-box__text" + (o.mono ? " illo-mono" : ""), "middle");
    if (o.sub != null) g += text(x + w / 2, cy + 15, o.sub, "illo-box__sub", "middle");
    return g + "</g>";
  }

  // A straight arrow with a filled head. cls picks the tone, e.g. "illo-tone-red".
  function arrow(x1, y1, x2, y2, cls, dashed) {
    var a = Math.atan2(y2 - y1, x2 - x1);
    var s = 7;
    var hx = x2 - Math.cos(a) * s;
    var hy = y2 - Math.sin(a) * s;
    var p1 = (hx + Math.sin(a) * s * 0.6) + " " + (hy - Math.cos(a) * s * 0.6);
    var p2 = (hx - Math.sin(a) * s * 0.6) + " " + (hy + Math.cos(a) * s * 0.6);
    return '<g class="illo-arrow-g ' + (cls || "illo-tone-muted") + '">' +
      '<line class="illo-arrow-line' + (dashed ? " is-dashed" : "") + '" x1="' + x1 + '" y1="' + y1 + '" x2="' + hx + '" y2="' + hy + '"/>' +
      '<path class="illo-arrow-head" d="M' + x2 + " " + y2 + " L" + p1 + " L" + p2 + ' z"/></g>';
  }

  // A small figure for crowds: queues of workers, callers, goroutines.
  // o = { tone, mood: "calm" | "wait" | "done", label }
  function mini(x, y, o) {
    o = o || {};
    var g = '<g class="illo-mini illo-tone-' + (o.tone || "blue") + (o.faded ? " is-faded" : "") + '">';
    g += '<path class="illo-mini__body" d="M' + (x - 10) + " " + (y + 28) + " q0 -16 10 -16 q10 0 10 16 z\"/>";
    g += '<circle class="illo-mini__head" cx="' + x + '" cy="' + y + '" r="7.5"/>';
    if (o.mood === "wait") g += text(x + 9, y - 6, "z", "illo-mini__z");
    if (o.label != null) g += text(x, y + 42, o.label, "illo-mini__label", "middle");
    return g + "</g>";
  }

  function check(x, y) {
    return '<g class="illo-check"><circle cx="' + x + '" cy="' + y + '" r="13"/><path d="M' + (x - 7) + " " + y + " l5 5 l9 -10\"/></g>";
  }

  function cross(x, y) {
    return '<g class="illo-cross"><circle cx="' + x + '" cy="' + y + '" r="13"/><path d="M' + (x - 5) + " " + (y - 5) + " l10 10 M" + (x + 5) + " " + (y - 5) + ' l-10 10"/></g>';
  }

  // ---- Shelf scene: shelves of boxes, window frames, header tags ----------
  //
  // sc = {
  //   slots: boxes per row used for sizing (defaults to the widest shelf),
  //   shelves: [{ cells: [cell|null, ...], label, faded }],
  //   windows: [{ name, shelf, from, len, cap, tone }],
  //   label: accessible description,
  // }
  // cell = { text, sub, kind: "new" | "over" | "hot" | "copied", was, delay }

  var W = 720;
  var PAD = 44;
  var GAP = 6;
  var TOP = 92;
  var ROW = 128;

  function scene(sc) {
    var slots = sc.slots || Math.max.apply(null, sc.shelves.map(function (s) { return s.cells.length; }));
    var cw = Math.min(72, (W - 2 * PAD - (slots - 1) * GAP) / slots);
    var bh = Math.max(30, Math.min(56, cw));
    var top = sc.windows.length ? TOP : 8;
    var h = top + sc.shelves.length * ROW;
    var out = [];

    function bx(i) { return PAD + i * (cw + GAP); }
    function by(k) { return top + k * ROW + 20; }

    sc.shelves.forEach(function (shelf, k) {
      var g = ['<g class="illo-shelf' + (shelf.faded ? " is-faded" : "") + '">'];
      var y = by(k);
      var n = shelf.cells.length;
      shelf.cells.forEach(function (c, i) { g.push(cell(bx(i), y, cw, bh, c)); });
      var px = PAD - 10;
      var pw = bx(n - 1) + cw - PAD + 20;
      var py = y + bh + 3;
      g.push('<rect class="illo-plank" x="' + px + '" y="' + py + '" width="' + pw + '" height="7" rx="3"/>');
      g.push('<path class="illo-bracket" d="M' + (px + 14) + " " + (py + 7) + " l0 9 l9 -9 z M" +
        (px + pw - 14) + " " + (py + 7) + " l0 9 l-9 -9 z\"/>");
      if (cw >= 22) {
        for (var i = 0; i < n; i++) g.push(text(bx(i) + cw / 2, py + 22, String(i), "illo-index", "middle"));
      }
      if (shelf.label) g.push(text(px + pw, py + 40, shelf.label, "illo-small", "end"));
      g.push("</g>");
      out.push(g.join(""));
    });

    // Frames: overlapping windows on one shelf are nested so each stays visible.
    var depth = {};
    var frames = [];
    sc.windows.forEach(function (win) {
      var j = depth[win.shelf] || 0;
      depth[win.shelf] = j + 1;
      var o = 5 + 6 * j;
      var x1 = bx(win.from) - o;
      var x2 = win.len > 0 ? bx(win.from + win.len - 1) + cw + o : x1 + 2 * o;
      var y = by(win.shelf) - o;
      var f = '<g class="illo-tone-' + win.tone + '">';
      f += '<rect class="illo-frame" x="' + x1 + '" y="' + y + '" width="' + (x2 - x1) + '" height="' + (bh + 2 * o) + '" rx="8"/>';
      var xc = bx(win.from + win.cap - 1) + cw + o;
      if (win.cap > win.len) {
        f += '<path class="illo-room" d="M' + x2 + " " + y + " H" + xc + " v8\"/>";
      }
      f += "</g>";
      frames.push({ svg: f, x: x1, y: y, win: win });
    });

    // Tags across the top, each tied to its frame with a string.
    var tagW = Math.min(156, (W - 2 * PAD - (frames.length - 1) * 14) / Math.max(frames.length, 1));
    frames.forEach(function (fr, t) {
      var x = PAD + t * (tagW + 14);
      var y = 10;
      var win = fr.win;
      var g = '<g class="illo-tone-' + win.tone + '">';
      var sx = x + tagW / 2;
      var sy = y + 54;
      var ex = fr.x + 14;
      var ey = fr.y;
      g += '<path class="illo-string" d="M' + sx + " " + sy + " C" + sx + " " + (sy + 26) + " " + ex + " " + (ey - 30) + " " + ex + " " + ey + '"/>';
      g += '<rect class="illo-tag" x="' + x + '" y="' + y + '" width="' + tagW + '" height="54" rx="9"/>';
      g += '<circle class="illo-tag-hole" cx="' + (x + 13) + '" cy="' + (y + 27) + '" r="4"/>';
      g += text(x + 26, y + 23, win.name, "illo-tag-name");
      g += text(x + 26, y + 42, "len " + win.len + " · cap " + win.cap, "illo-tag-meta");
      g += "</g>";
      out.push(g);
    });
    frames.forEach(function (fr) { out.push(fr.svg); });

    return svg(W, h, sc.label, out.join(""), "illo__svg--scene");
  }

  function cell(x, y, w, h, c) {
    if (!c) {
      return '<rect class="illo-slot" x="' + x + '" y="' + y + '" width="' + w + '" height="' + h + '" rx="6"/>';
    }
    var cls = "illo-crate" + (c.kind ? " illo-crate--" + c.kind : "");
    var style = c.delay ? ' style="animation-delay:' + c.delay + 'ms"' : "";
    var g = '<g class="' + cls + '"' + style + ">";
    g += '<rect class="illo-crate__body" x="' + x + '" y="' + y + '" width="' + w + '" height="' + h + '" rx="6"/>';
    if (h >= 40) {
      g += '<rect class="illo-crate__lid" x="' + (x + 3) + '" y="' + (y + 3) + '" width="' + (w - 6) + '" height="7" rx="3"/>';
    }
    if (w >= 22 && c.text != null) {
      var cy = y + h / 2 + (c.sub ? 0 : 5) + (h >= 40 ? 3 : 0);
      g += text(x + w / 2, cy, c.text, "illo-crate__text", "middle");
      if (c.sub) g += text(x + w / 2, cy + 14, c.sub, "illo-crate__sub", "middle");
    }
    if (c.was) {
      // The lost value drops below the shelf, under its box.
      var wy = y + h + 40;
      g += text(x + w / 2, wy, c.was, "illo-was", "middle");
      g += '<line class="illo-was-strike" x1="' + (x + w / 2 - 18) + '" y1="' + (wy - 4) + '" x2="' + (x + w / 2 + 18) + '" y2="' + (wy - 4) + '"/>';
    }
    return g + "</g>";
  }

  function filled(n, cap, make) {
    var cells = [];
    for (var i = 0; i < cap; i++) cells.push(i < n ? make(i) : null);
    return cells;
  }

  function person(x, y, mood) {
    var g = '<g class="illo-person">';
    g += '<path class="illo-person__body" d="M' + (x - 22) + " " + (y + 62) + " q0 -34 22 -34 q22 0 22 34 z\"/>";
    g += '<circle class="illo-person__head" cx="' + x + '" cy="' + y + '" r="15"/>';
    g += '<path class="illo-person__hair" d="M' + (x - 15) + " " + (y - 2) + " q2 -16 15 -16 q14 0 15 14 q-9 -6 -30 2 z\"/>";
    g += '<circle class="illo-person__eye" cx="' + (x - 5) + '" cy="' + (y + 1) + '" r="1.6"/>';
    g += '<circle class="illo-person__eye" cx="' + (x + 5) + '" cy="' + (y + 1) + '" r="1.6"/>';
    if (mood === "worried") {
      g += '<path class="illo-person__line" d="M' + (x - 5) + " " + (y + 10) + " q5 -4 10 0\"/>";
      g += '<path class="illo-person__drop" d="M' + (x + 19) + " " + (y - 6) + " q4 6 0 9 q-4 -3 0 -9 z\"/>";
      g += '<path class="illo-person__line" d="M' + (x - 16) + " " + (y + 36) + " q-12 -20 -2 -40\"/>";
    } else if (mood === "happy") {
      g += '<path class="illo-person__line" d="M' + (x - 6) + " " + (y + 7) + " q6 6 12 0\"/>";
    } else {
      g += '<path class="illo-person__line" d="M' + (x - 4) + " " + (y + 8) + " h8\"/>";
    }
    return g + "</g>";
  }

  function laptop(x, y, w, lines, tone) {
    var h = w * 0.62;
    var g = '<g class="illo-laptop">';
    g += '<rect class="illo-laptop__screen" x="' + x + '" y="' + y + '" width="' + w + '" height="' + h + '" rx="5"/>';
    g += '<path class="illo-laptop__base" d="M' + (x - 8) + " " + (y + h + 2) + " h" + (w + 16) + " l-6 7 h" + -(w + 4) + ' z"/>';
    lines.forEach(function (l, i) {
      g += text(x + 7, y + 17 + i * 13, l.t, "illo-laptop__text" + (l.tone ? " illo-ink-" + l.tone : ""));
    });
    return g + "</g>";
  }

  // ---- Containers ----------------------------------------------------------

  function figure(el, svgStr, caption) {
    el.innerHTML = '<figure class="illo__figure">' + svgStr +
      (caption ? "<figcaption>" + caption + "</figcaption>" : "") + "</figure>";
  }

  // cfg = { code: [lines] (optional), steps: [{ line, say, draw() -> svg }] }
  function stepper(el, cfg) {
    var steps = cfg.steps;
    var html = "";
    if (cfg.code) {
      html += '<pre class="illo__code"><code>' + cfg.code.map(function (l, i) {
        return '<span class="illo__line" data-line="' + i + '">' + esc(l) + "</span>";
      }).join("\n") + "</code></pre>";
    }
    html += '<div class="illo__stage"></div>' +
      '<p class="illo__say" aria-live="polite"></p>' +
      '<div class="illo__controls illo__controls--steps">' +
      '<button type="button" class="illo__btn" data-act="prev">← Back</button>' +
      '<span class="illo__dots"></span>' +
      '<button type="button" class="illo__btn illo__btn--primary" data-act="next">Next →</button>' +
      "</div>";
    el.innerHTML = html;

    var stage = el.querySelector(".illo__stage");
    var say = el.querySelector(".illo__say");
    var dots = el.querySelector(".illo__dots");
    var lines = el.querySelectorAll(".illo__line");
    var prev = el.querySelector('[data-act="prev"]');
    var next = el.querySelector('[data-act="next"]');
    var at = 0;

    function draw() {
      var s = steps[at];
      stage.innerHTML = s.draw();
      say.textContent = s.say;
      var cur = [].concat(s.line == null ? [] : s.line);
      var last = cur.length ? Math.max.apply(null, cur) : -1;
      lines.forEach(function (ln, i) {
        ln.classList.toggle("is-current", cur.indexOf(i) >= 0);
        ln.classList.toggle("is-done", i < last && cur.indexOf(i) < 0);
      });
      dots.innerHTML = steps.map(function (_, i) {
        return '<button type="button" class="illo__dot' + (i === at ? " is-current" : "") +
          '" data-step="' + i + '" aria-label="Step ' + (i + 1) + '"></button>';
      }).join("");
      prev.disabled = at === 0;
      next.disabled = at === steps.length - 1;
    }

    el.addEventListener("click", function (e) {
      var b = e.target.closest("button");
      if (!b) return;
      if (b.getAttribute("data-act") === "prev" && at > 0) at--;
      if (b.getAttribute("data-act") === "next" && at < steps.length - 1) at++;
      if (b.hasAttribute("data-step")) at = Number(b.getAttribute("data-step"));
      draw();
    });
    el.addEventListener("keydown", function (e) {
      if (e.key === "ArrowRight" && at < steps.length - 1) { at++; draw(); }
      if (e.key === "ArrowLeft" && at > 0) { at--; draw(); }
    });
    draw();
  }

  // panels = [{ svg, cap }], cap is trusted HTML written in the day files.
  function comic(el, panels, note) {
    el.innerHTML =
      '<div class="illo-comic">' +
      panels.map(function (p, i) {
        return '<figure class="illo-comic__panel">' + p.svg +
          '<figcaption><span class="illo-comic__n">' + (i + 1) + "</span>" + p.cap + "</figcaption></figure>";
      }).join("") +
      "</div>" +
      (note ? '<p class="illo__note">' + note + "</p>" : "");
  }

  // A panel drawing for comic(): 200 x 140 with a small stamp in the corner.
  function panel(label, stamp, body) {
    return svg(200, 140, label, (stamp ? text(10, 18, stamp, "illo-stamp") : "") + body);
  }

  // The controls row, stage and readout most sandboxes share.
  function sandbox(el, controlsHtml) {
    el.innerHTML =
      '<div class="illo__controls">' + controlsHtml + "</div>" +
      '<div class="illo__stage"></div>' +
      '<p class="illo__readout"></p>' +
      '<p class="illo__say" aria-live="polite"></p>';
    return {
      stage: el.querySelector(".illo__stage"),
      readout: el.querySelector(".illo__readout"),
      say: el.querySelector(".illo__say"),
    };
  }

  function btn(act, label, primary) {
    return '<button type="button" class="illo__btn' + (primary ? " illo__btn--primary" : "") +
      '" data-act="' + act + '">' + esc(label) + "</button>";
  }

  function select(name, label, options) {
    return '<label class="illo__field">' + esc(label) + ' <select class="illo__select" data-name="' + name + '">' +
      options.map(function (o) {
        return '<option value="' + esc(o[0]) + '"' + (o[2] ? " selected" : "") + ">" + esc(o[1]) + "</option>";
      }).join("") + "</select></label>";
  }

  function readout(pairs) {
    return pairs.map(function (p) { return "<span>" + esc(p[0]) + " <b>" + esc(p[1]) + "</b></span>"; }).join("");
  }

  // ---- Registry ------------------------------------------------------------

  var REGISTRY = {};

  function refresh() {
    document.querySelectorAll(".illo[data-illo]:not([data-ready])").forEach(function (el) {
      var draw = REGISTRY[el.getAttribute("data-illo")];
      if (!draw) return;
      el.setAttribute("data-ready", "");
      draw(el);
    });
  }

  // Day files load after this one, possibly after document$ first fired, so
  // each registration schedules a pass over the page.
  var pending = false;
  function register(name, fn) {
    REGISTRY[name] = fn;
    if (pending) return;
    pending = true;
    setTimeout(function () { pending = false; refresh(); }, 0);
  }

  window.Illo = {
    esc: esc, svg: svg, text: text, box: box, arrow: arrow, check: check, cross: cross, mini: mini,
    scene: scene, cell: cell, filled: filled, person: person, laptop: laptop,
    figure: figure, stepper: stepper, comic: comic, panel: panel,
    sandbox: sandbox, btn: btn, select: select, readout: readout,
    register: register, refresh: refresh,
  };

  if (window.document$ && typeof window.document$.subscribe === "function") {
    window.document$.subscribe(refresh);
  } else {
    document.addEventListener("DOMContentLoaded", refresh);
  }
})();
