/* Day 7 illustrations: singleflight sends one goroutine to the database for
 * everyone, and two counters on one cache line make two cores fight. */
(function () {
  "use strict";
  if (typeof window === "undefined") return;
  var I = window.Illo;

  // ---- singleflight -----------------------------------------------------------

  // callers: [{ tone, mood, label, faded }]; o: { leader, db, result, pods }
  function flight(callers, o) {
    var out = [];
    callers.forEach(function (c, i) { out.push(I.mini(70, 50 + i * 70, c)); });
    out.push(I.box(220, 96, 190, 92, { tone: o.group ? "blue" : "muted", text: o.group ? "g.Do(\"m42\", load)" : "cache miss on m42", sub: o.group ? o.group : "", mono: true, rx: 12 }));
    callers.forEach(function (c, i) {
      out.push(I.arrow(100, 64 + i * 70, 216, 142, o.arrows === "back" ? "illo-tone-green" : "illo-tone-muted", o.arrows === "wait" && i > 0));
    });
    out.push('<path class="illo-db" d="M560 92 a60 14 0 0 0 120 0 v100 a60 14 0 0 1 -120 0 z"/><ellipse class="illo-db__top" cx="620" cy="92" rx="60" ry="14"/>');
    out.push(I.text(620, 150, "Postgres", "illo-box__text", "middle"));
    out.push(I.text(620, 222, "queries: " + o.db, "illo-small illo-mono", "middle"));
    if (o.leader) out.push(I.arrow(410, 142, 556, 142, "illo-tone-orange"));
    if (o.result) out.push(I.text(315, 214, o.result, "illo-small illo-mono", "middle"));
    return I.svg(720, 250, o.label, out.join(""), "illo__svg--scene");
  }

  function pods() {
    var out = [];
    [0, 1].forEach(function (k) {
      var x = 40 + k * 260;
      out.push(I.box(x, 30, 230, 160, { tone: "muted", rx: 12 }));
      out.push(I.text(x + 14, 52, "pod " + (k + 1) + ": its own Group", "illo-box__text"));
      for (var i = 0; i < 3; i++) out.push(I.mini(x + 40 + i * 34, 90, { tone: i === 0 ? "orange" : "blue", mood: i ? "wait" : null }));
      out.push(I.arrow(x + 200, 110, 590, 110 + (k ? 20 : -20), "illo-tone-orange"));
    });
    out.push('<path class="illo-db" d="M600 72 a50 12 0 0 0 100 0 v80 a50 12 0 0 1 -100 0 z"/><ellipse class="illo-db__top" cx="650" cy="72" rx="50" ry="12"/>');
    out.push(I.text(650, 124, "2 queries", "illo-small illo-mono", "middle"));
    out.push(I.text(40, 222, "singleflight dedupes per process. Ten pods can still mean ten loads (Day 11).", "illo-small"));
    return I.svg(720, 240, "Two pods each send one query", out.join(""), "illo__svg--scene");
  }

  function singleflight(el) {
    var three = function (t) { return [{ tone: t[0], label: "req 1" }, { tone: t[1], label: "req 2", mood: t[3] }, { tone: t[2], label: "req 3", mood: t[3] }]; };
    I.stepper(el, {
      code: ['v, err, shared := g.Do("m42", func() (any, error) {', '    return db.Merchant(ctx, "m42")', "})"],
      steps: [
        { line: 0, say: "Three requests for merchant m42 arrive at once, right after its cache entry expired. Without help, that's three identical queries.",
          draw: function () { return flight(three(["blue", "blue", "blue"]), { db: 0, label: "Three callers miss the cache" }); } },
        { line: [0, 1], say: "g.Do lets the first caller in to run load. The other two join the same in-flight call and wait for it instead of starting their own.",
          draw: function () { return flight(three(["orange", "blue", "blue", "wait"]), { group: "1 call in flight, 2 waiting", leader: true, db: 1, arrows: "wait", label: "One caller queries, two wait" }); } },
        { line: 2, say: "The one result goes back to all three callers, with shared = true. One query instead of three. They all get the same value, so treat it as read-only.",
          draw: function () { return flight(three(["green", "green", "green"]), { group: "result shared by 3", db: 1, arrows: "back", result: "shared == true", label: "All three get the same result" }); } },
        { line: null, say: "The group lives in one process. Each pod has its own, so a cold start across many pods still sends one query per pod.",
          draw: pods },
      ],
    });
  }

  // ---- false-sharing -----------------------------------------------------------

  function line(x, y, cells, label) {
    var out = [I.text(x, y - 8, label, "illo-small")];
    var w = 600 / cells.length;
    cells.forEach(function (c, i) {
      out.push(I.box(x + i * w, y, w - 2, 40, { tone: c.tone || "muted", text: c.text, mono: true, rx: 4, solid: !!c.tone, dashed: !c.tone }));
    });
    return out.join("");
  }

  function cores(y, fight) {
    var out = [];
    out.push(I.box(60, y, 130, 46, { tone: "blue", text: "core 0", sub: "writes hits" }));
    out.push(I.box(530, y, 130, 46, { tone: "green", text: "core 1", sub: "writes misses" }));
    if (fight) {
      out.push(I.arrow(195, y + 14, 525, y + 14, "illo-tone-red"));
      out.push(I.arrow(525, y + 32, 195, y + 32, "illo-tone-red"));
      out.push(I.text(360, y + 10, "the whole line bounces on every write", "illo-small illo-text-red", "middle"));
    }
    return out.join("");
  }

  function falseSharing(el) {
    var body = "";
    body += cores(20, true);
    body += line(60, 98, [{ text: "hits", tone: "blue" }, { text: "misses", tone: "green" }, {}, {}, {}, {}, {}, {}], "one 64-byte cache line: two 8-byte counters side by side");
    body += cores(190, false);
    body += line(60, 268, [{ text: "hits", tone: "blue" }, {}, {}, {}], "padded: each counter on its own line");
    body += line(60, 330, [{ text: "misses", tone: "green" }, {}, {}, {}], "");
    body += I.text(360, 212, "no traffic: each core keeps its own line", "illo-small illo-text-green", "middle");
    I.figure(el, I.svg(720, 380, "Two counters on one cache line make two cores invalidate each other; padding puts them on separate lines.", body, "illo__svg--scene"),
      "Caches move memory in whole lines. Two counters on one line, written by different cores, make that line bounce between them though nothing is logically shared. Padding (<code>_ [128 - 16]byte</code>) gives each its own.");
  }

  I.register("singleflight", singleflight);
  I.register("false-sharing", falseSharing);
})();
