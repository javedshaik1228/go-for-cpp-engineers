/* Day 4 illustrations: the stack and the heap, the collector as a painter,
 * and the GOGC / GOMEMLIMIT knobs. */
(function () {
  "use strict";

  // ---- Model: heap over time under GOGC and GOMEMLIMIT ---------------------
  //
  // A deliberately simple picture of the pacer: the program allocates at a
  // steady rate; when the heap reaches the goal a cycle runs and the heap drops
  // back to the live set. goal = live * (1 + GOGC/100), lowered to the memory
  // limit when one is set. GOGC "off" with no limit means no goal at all.

  function heapGoal(gogc, limit, live) {
    var goal = gogc === "off" ? Infinity : live * (1 + gogc / 100);
    if (limit) goal = Math.min(goal, limit);
    return goal;
  }

  function gcSim(o) {
    var goal = heapGoal(o.gogc, o.limit, o.live);
    var headroom = goal - o.live;
    // Below ~15% headroom over the live heap the GC is effectively always on.
    var thrash = headroom < 0.15 * o.live;
    var gap = Math.max(headroom, 1);
    var pts = [[0, o.live]];
    var cycles = 0;
    var t = 0;
    var heap = o.live;
    if (goal === Infinity) {
      pts.push([o.T, o.live + o.rate * o.T]);
      return { goal: goal, cycles: 0, peak: o.live + o.rate * o.T, pts: pts, thrash: false };
    }
    while (t < o.T) {
      var dt = gap / o.rate;
      if (t + dt > o.T) {
        pts.push([o.T, heap + o.rate * (o.T - t)]);
        break;
      }
      t += dt;
      pts.push([t, o.live + gap]);
      pts.push([t, o.live]);
      heap = o.live;
      cycles++;
    }
    return { goal: goal, cycles: cycles, peak: o.live + gap, pts: pts, thrash: thrash };
  }

  var model = { heapGoal: heapGoal, gcSim: gcSim };
  if (typeof module === "object" && module.exports) module.exports = model;
  if (typeof window === "undefined") return;
  var I = window.Illo;

  // ---- escape: stack frames and the heap -----------------------------------

  var ESC_CODE = [
    "func onStack() int64 {",
    "    a := Amount{minor: 5}",
    "    p := &a          // the address never leaves the frame",
    "    return p.minor",
    "}",
    "func makeAmount() *Amount {",
    "    a := Amount{minor: 5}",
    "    return &a        // -gcflags=-m: moved to heap: a",
    "}",
  ];

  // frames: [{ name, vars: [{ name, ptr: "stack" | "heap" }] }] bottom-up.
  function memory(frames, heap, label, note) {
    var out = [];
    out.push(I.text(40, 22, "stack (one goroutine)", "illo-small"));
    out.push('<line class="illo-ground" x1="30" y1="252" x2="310" y2="252"/>');
    var y = 252;
    var heapBox = { x: 430, y: 60, w: 250, h: 70 };
    frames.forEach(function (f) {
      var h = 30 + f.vars.length * 30;
      y -= h + 6;
      out.push(I.box(40, y, 260, h, { tone: f.tone || "muted", rx: 8 }));
      out.push(I.text(52, y + 20, f.name, "illo-box__text illo-mono"));
      f.vars.forEach(function (v, i) {
        var vy = y + 30 + i * 30;
        out.push(I.box(140, vy, 140, 24, { tone: v.tone || "muted", text: v.name, mono: true, rx: 5 }));
        if (v.ptr === "heap") out.push(I.arrow(280, vy + 12, heapBox.x, heapBox.y + 35, "illo-tone-orange"));
        if (v.ptr === "local") out.push(I.arrow(150, vy + 2, 150, vy - 4, "illo-tone-green"));
      });
    });
    out.push('<rect class="illo-heap" x="400" y="30" width="300" height="222" rx="14"/>');
    out.push(I.text(416, 52, "heap: the garbage collector frees it", "illo-small"));
    if (heap) out.push(I.box(heapBox.x, heapBox.y + 12, heapBox.w, 46, { tone: "orange", text: heap, mono: true, solid: true }));
    if (note) out.push(I.text(416, 236, note, "illo-small"));
    return I.svg(720, 268, label, out.join(""), "illo__svg--scene");
  }

  function escape(el) {
    var main = { name: "main", vars: [] };
    I.stepper(el, {
      code: ESC_CODE,
      steps: [
        { line: [0, 1, 2], say: "onStack's frame holds a and p. p points at a, but p never leaves the frame, so the compiler keeps a on the stack, & or not.",
          draw: function () {
            return memory([main, { name: "onStack", tone: "green", vars: [{ name: "a Amount", tone: "green" }, { name: "p = &a", tone: "green" }] }],
              null, "onStack's frame holds a and a pointer to it", "nothing here yet");
          } },
        { line: [3, 4], say: "When onStack returns, its frame is simply popped. No free, no GC work: a is gone with the frame.",
          draw: function () { return memory([main], null, "The onStack frame is gone", "still nothing: stack memory needs no GC"); } },
        { line: [5, 6, 7], say: "makeAmount returns &a, so a would outlive its frame. Escape analysis proves that at compile time and allocates a on the heap from the start.",
          draw: function () {
            return memory([main, { name: "makeAmount", tone: "orange", vars: [{ name: "&a", ptr: "heap", tone: "orange" }] }],
              "a Amount{minor: 5}", "makeAmount's a lives on the heap", "moved to heap: a");
          } },
        { line: 8, say: "The frame pops; the caller's pointer keeps a alive on the heap. In C++ this would dangle. In Go the GC frees a once nothing points at it.",
          draw: function () {
            return memory([{ name: "main", vars: [{ name: "x := makeAmount()", ptr: "heap", tone: "orange" }] }],
              "a Amount{minor: 5}", "main's x points at a on the heap", "freed when unreachable");
          } },
      ],
    });
  }

  // ---- gc-mark: the tri-color painter --------------------------------------

  var NODES = {
    A: [230, 70], B: [230, 190], C: [370, 50], D: [510, 70], E: [370, 190],
    F: [560, 200], G: [660, 200], H: [500, 150],
  };
  var EDGES = [["roots", "A"], ["roots", "B"], ["A", "C"], ["C", "D"], ["B", "E"], ["F", "G"]];

  function heapGraph(colors, extraEdges, o) {
    o = o || {};
    var out = [];
    out.push(I.box(30, 90, 110, 80, { tone: "blue", text: "roots", sub: "stacks, globals" }));
    function at(n) { return n === "roots" ? [140, 130] : NODES[n]; }
    EDGES.concat(extraEdges || []).forEach(function (e) {
      var a = at(e[0]);
      var b = at(e[1]);
      var dx = b[0] - a[0];
      var dy = b[1] - a[1];
      var d = Math.sqrt(dx * dx + dy * dy);
      var r = 22;
      var sx = e[0] === "roots" ? a[0] : a[0] + dx / d * r;
      var sy = e[0] === "roots" ? a[1] : a[1] + dy / d * r;
      out.push(I.arrow(sx, sy, b[0] - dx / d * (r + 2), b[1] - dy / d * (r + 2), e[2] || "illo-tone-muted"));
    });
    Object.keys(NODES).forEach(function (n) {
      var c = colors[n] || "white";
      var p = NODES[n];
      out.push('<g class="illo-obj is-' + c + '"><circle cx="' + p[0] + '" cy="' + p[1] + '" r="22"/>' +
        I.text(p[0], p[1] + 5, n, "illo-obj__text", "middle") + "</g>");
    });
    // Legend
    [["white", "white: not yet proven live"], ["grey", "grey: found, not yet scanned"], ["black", "black: live and scanned"]]
      .forEach(function (l, i) {
        var x = 40 + i * 225;
        out.push('<g class="illo-obj is-' + l[0] + '"><circle cx="' + x + '" cy="262" r="8"/></g>');
        out.push(I.text(x + 14, 266, l[1], "illo-small"));
      });
    if (o.note) out.push(I.text(690, 30, o.note, "illo-small", "end"));
    return I.svg(720, 280, o.label || "Objects on the heap", out.join(""), "illo__svg--scene");
  }

  function gcMark(el) {
    var barrier = [["E", "H", "illo-tone-orange"]];
    I.stepper(el, {
      steps: [
        { say: "A cycle starts with every object white: nothing has been proven live yet. Your goroutines keep running throughout.",
          draw: function () { return heapGraph({}, [], { label: "All objects white" }); } },
        { say: "The painter starts at the roots (goroutine stacks and globals) and paints everything they point at grey: found, not yet scanned.",
          draw: function () { return heapGraph({ A: "grey", B: "grey" }, [], { label: "A and B grey" }); } },
        { say: "Scanning a grey object paints it black and its children grey. A and B are done; C and E are next.",
          draw: function () { return heapGraph({ A: "black", B: "black", C: "grey", E: "grey" }, [], { label: "A and B black, C and E grey" }); } },
        { say: "Meanwhile your code stores a pointer to H in E. The write barrier, on only while marking, paints H grey so the painter can't miss it.",
          draw: function () { return heapGraph({ A: "black", B: "black", C: "black", E: "black", D: "grey", H: "grey" }, barrier, { note: "write barrier: E.next = H", label: "The write barrier shades H grey" }); } },
        { say: "No grey objects left: marking is done. Everything black is live. F and G point at each other, but nothing reaches them.",
          draw: function () { return heapGraph({ A: "black", B: "black", C: "black", D: "black", E: "black", H: "black" }, barrier, { label: "Marking finished" }); } },
        { say: "Sweeping reclaims the white objects, lazily, as new allocations need the space. Nothing moves: Go's collector never compacts.",
          draw: function () { return heapGraph({ A: "black", B: "black", C: "black", D: "black", E: "black", H: "black", F: "freed", G: "freed" }, barrier, { note: "F and G swept", label: "F and G freed" }); } },
      ],
    });
  }

  // ---- gogc: the heap goal --------------------------------------------------

  function gogc(el) {
    var ui = I.sandbox(el,
      I.select("gogc", "GOGC", [["50", "50"], ["100", "100 (default)", true], ["200", "200"], ["off", "off"]]) +
      I.select("limit", "GOMEMLIMIT", [["0", "not set", true], ["80", "80 MiB"], ["48", "48 MiB"]]) +
      I.select("live", "live heap", [["16", "16 MiB"], ["32", "32 MiB", true], ["44", "44 MiB"]]));
    var X0 = 60;
    var X1 = 690;
    var Y0 = 250;
    var Y1 = 20;
    var maxY = 140;
    var T = 60;
    var rate = 8;

    function draw() {
      var v = {};
      el.querySelectorAll("select").forEach(function (s) { v[s.getAttribute("data-name")] = s.value; });
      var g = v.gogc === "off" ? "off" : Number(v.gogc);
      var limit = Number(v.limit) || 0;
      var live = Number(v.live);
      var sim = gcSim({ gogc: g, limit: limit, live: live, rate: rate, T: T });
      function sx(t) { return X0 + (t / T) * (X1 - X0); }
      function sy(m) { return Y0 - (Math.min(m, maxY) / maxY) * (Y0 - Y1); }
      var out = [];
      for (var m = 0; m <= maxY; m += 20) {
        out.push('<line class="illo-grid" x1="' + X0 + '" y1="' + sy(m) + '" x2="' + X1 + '" y2="' + sy(m) + '"/>');
        out.push(I.text(X0 - 8, sy(m) + 4, m + "", "illo-index", "end"));
      }
      out.push(I.text(X0 - 8, Y1 - 6, "MiB", "illo-index", "end"));
      out.push(I.text(X1, Y0 + 20, "time →", "illo-index", "end"));
      out.push('<line class="illo-live" x1="' + X0 + '" y1="' + sy(live) + '" x2="' + X1 + '" y2="' + sy(live) + '"/>');
      out.push(I.text(X1 - 4, sy(live) + 14, "live heap", "illo-small", "end"));
      if (sim.goal !== Infinity && sim.goal <= maxY) {
        out.push('<line class="illo-goal" x1="' + X0 + '" y1="' + sy(sim.goal) + '" x2="' + X1 + '" y2="' + sy(sim.goal) + '"/>');
        out.push(I.text(X1 - 4, sy(sim.goal) - 6, "heap goal", "illo-small illo-text-green", "end"));
      }
      if (limit) {
        out.push('<line class="illo-limit" x1="' + X0 + '" y1="' + sy(limit) + '" x2="' + X1 + '" y2="' + sy(limit) + '"/>');
        out.push(I.text(X0 + 6, sy(limit) - 6, "GOMEMLIMIT", "illo-small illo-text-red"));
      }
      var d = sim.pts.map(function (p, i) { return (i ? "L" : "M") + sx(p[0]) + " " + sy(p[1]); }).join(" ");
      out.push('<path class="illo-heapline' + (sim.thrash ? " is-thrash" : "") + '" d="' + d + '"/>');
      ui.stage.innerHTML = I.svg(720, 270, "Heap size over time with GOGC " + v.gogc + ".", out.join(""));
      ui.readout.innerHTML = I.readout([
        ["heap goal", sim.goal === Infinity ? "none" : Math.round(sim.goal) + " MiB"],
        ["GC cycles in this window", sim.goal === Infinity ? "0" : sim.cycles + (sim.thrash ? "+" : "")],
        ["peak heap", sim.goal === Infinity ? "unbounded" : Math.round(sim.peak) + " MiB"],
      ]);
      if (sim.goal === Infinity) {
        ui.say.textContent = "GOGC=off with no memory limit: the collector never runs and the heap grows until the process runs out of memory.";
      } else if (sim.thrash) {
        ui.say.textContent = "The limit leaves almost no room above the live heap, so the GC runs nearly all the time. The runtime caps its CPU share, so you get a slowdown rather than a stall, but you get a slowdown.";
      } else if (limit && sim.goal === limit) {
        ui.say.textContent = "The memory limit is below what GOGC would allow, so the limit sets the goal and the GC runs more often than GOGC alone says.";
      } else {
        ui.say.textContent = "Each tooth is one GC cycle. The heap may grow to live × (1 + GOGC/100) before the next cycle. Raise GOGC: fewer cycles, more memory.";
      }
    }

    el.addEventListener("change", draw);
    draw();
  }

  I.register("escape", escape);
  I.register("gc-mark", gcMark);
  I.register("gogc", gogc);
})();
