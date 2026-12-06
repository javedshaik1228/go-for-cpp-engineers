/* Day 6 illustrations: a context tree burns like a fuse, downward only, and
 * a goroutine left waiting on a channel nobody reads waits forever. */
(function () {
  "use strict";
  if (typeof window === "undefined") return;
  var I = window.Illo;

  // ---- ctx-tree --------------------------------------------------------------

  var POS = {
    bg: [360, 34], srv: [360, 104], req: [360, 174],
    db: [130, 258], bank: [360, 258], audit: [590, 258],
  };
  var NAMES = {
    bg: "Background()", srv: "server context", req: "request",
    db: "db query", bank: "bank call", audit: "audit log",
  };
  var TREE = [["bg", "srv"], ["srv", "req"], ["req", "db"], ["req", "bank"], ["req", "audit", "detached"]];

  // nodes: { id: { tone, sub } }; burnt: ids whose incoming fuse has burnt.
  function tree(nodes, burnt, label) {
    var out = [];
    TREE.forEach(function (e) {
      var a = POS[e[0]];
      var b = POS[e[1]];
      var cls = "illo-fuse" + (e[2] ? " is-detached" : "") + (burnt.indexOf(e[1]) >= 0 ? " is-burnt" : "");
      out.push('<path class="' + cls + '" d="M' + a[0] + " " + (a[1] + 23) + " C" + a[0] + " " + (a[1] + 50) + " " + b[0] + " " + (b[1] - 50) + " " + b[0] + " " + (b[1] - 23) + '"/>');
    });
    Object.keys(POS).forEach(function (id) {
      var n = nodes[id] || {};
      var p = POS[id];
      out.push(I.box(p[0] - 104, p[1] - 23, 208, 46, { tone: n.tone || "muted", text: NAMES[id], sub: n.sub, mono: true }));
    });
    out.push(I.text(704, 330, "dashed: keeps values, ignores cancellation", "illo-small", "end"));
    return I.svg(720, 340, label, out.join(""), "illo__svg--scene");
  }

  function ctxTree(el) {
    var base = {
      bg: { tone: "muted", sub: "never cancelled" }, srv: { tone: "blue", sub: "lives as long as the server" },
      req: { tone: "blue", sub: "WithTimeout(300ms)" }, db: { tone: "blue", sub: "WithCancel" },
      bank: { tone: "blue", sub: "WithTimeout(2s)" }, audit: { tone: "blue", sub: "WithoutCancel" },
    };
    function patch(changes) {
      var o = {};
      Object.keys(base).forEach(function (k) { o[k] = changes[k] || base[k]; });
      return o;
    }
    var steps = [
      { say: "Every derived context is a child of the one it came from. The request context hangs off the server's, and each piece of work hangs off the request.",
        nodes: patch({}), burnt: [] },
      { say: "A child's deadline is the earlier of its own and its parent's. The bank call asked for 2s but inherits the request's 300ms.",
        nodes: patch({ bank: { tone: "orange", sub: "2s, capped at 300ms" } }), burnt: [] },
      { say: "The db query finishes and its deferred cancel() runs. Only that branch goes out: cancellation burns down the fuse, never up, so the request carries on.",
        nodes: patch({ db: { tone: "red", sub: "Err() == Canceled" } }), burnt: ["db"] },
      { say: "300ms pass. The request context and everything below it close their Done channels with DeadlineExceeded. The WithoutCancel branch keeps the values and keeps running; the server context is untouched.",
        nodes: patch({ req: { tone: "red", sub: "DeadlineExceeded" }, db: { tone: "red", sub: "Err() == Canceled" }, bank: { tone: "red", sub: "DeadlineExceeded" }, audit: { tone: "green", sub: "never cancelled" } }),
        burnt: ["req", "db", "bank"] },
    ];
    I.stepper(el, {
      steps: steps.map(function (s) { return { say: s.say, draw: function () { return tree(s.nodes, s.burnt, s.say); } }; }),
    });
  }

  // ---- leak-comic -------------------------------------------------------------

  function workers(states) {
    // states: array of { tone, mood, label, faded } for workers 1..4
    return states.map(function (s, i) { return I.mini(108 + i * 26, 52, s); }).join("");
  }

  function leakComic(el) {
    var p1 = I.panel("feesFor starts four lookups that each send on an unbuffered channel.", "fan out",
      I.person(40, 64, "calm") +
      workers([{ label: "1" }, { label: "2" }, { label: "3" }, { label: "4" }]) +
      I.box(96, 104, 98, 30, { tone: "muted", text: "replies", sub: "unbuffered", rx: 5 }));
    var p2 = I.panel("Reply 2 is an error, so feesFor returns early.", "first error",
      I.person(40, 64, "worried") +
      workers([{ label: "1", tone: "green" }, { label: "2", tone: "red" }, { label: "3" }, { label: "4" }]) +
      I.text(10, 132, "return nil, r.err", "illo-small illo-mono") + I.arrow(70, 40, 20, 40, "illo-tone-red"));
    var p3 = I.panel("Workers 3 and 4 finish and try to send, but nobody will ever receive. They wait forever.", "forever",
      I.box(16, 60, 56, 56, { tone: "muted", text: "no one", sub: "reading", dashed: true }) +
      workers([{ faded: true, label: "1" }, { faded: true, label: "2" }, { tone: "orange", mood: "wait", label: "3" }, { tone: "orange", mood: "wait", label: "4" }]) +
      I.text(96, 132, "+2 goroutines per call", "illo-small"));
    var p4 = I.panel("With errgroup and a context, the first error cancels the others and nothing is left waiting.", "the fix",
      I.person(40, 64, "happy") +
      workers([{ tone: "green", label: "1" }, { tone: "red", label: "2" }, { faded: true, label: "3" }, { faded: true, label: "4" }]) +
      I.check(176, 26) + I.text(96, 132, "errgroup + ctx", "illo-small illo-mono"));
    I.comic(el, [
      { svg: p1, cap: "<code>feesFor</code> starts one goroutine per merchant. Each sends its reply on an <b>unbuffered</b> channel, so a send waits for a receive." },
      { svg: p2, cap: "Reply 2 is an error. <code>feesFor</code> returns early and stops receiving." },
      { svg: p3, cap: "Workers 3 and 4 finish and try to send. Nobody will ever receive, so they block forever, and their stacks and everything they reference stay in memory." },
      { svg: p4, cap: "The fix: <code>errgroup.WithContext</code>. The first error cancels the context, the other lookups return early, and <code>Wait</code> collects them all." },
    ], "One leaked pair of goroutines per failed request: a memory leak with a slow fuse.");
  }

  I.register("ctx-tree", ctxTree);
  I.register("leak-comic", leakComic);
})();
