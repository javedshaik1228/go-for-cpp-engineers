/* Day 5 illustrations: the scheduler as desks (P) staffed by threads (M)
 * working through queues of goroutines (G), and a channel as a conveyor. */
(function () {
  "use strict";

  // ---- Model: a channel ----------------------------------------------------

  function chanNew(cap) {
    return { cap: cap, buf: [], sendq: [], recvq: [], closed: false, nv: 1, nr: 1, got: null, event: null };
  }

  function copy(c) {
    return {
      cap: c.cap, buf: c.buf.slice(), sendq: c.sendq.slice(), recvq: c.recvq.slice(),
      closed: c.closed, nv: c.nv, nr: c.nr, got: c.got, event: null,
    };
  }

  // ch <- v, from a new sending goroutine.
  function chanSend(c0) {
    var c = copy(c0);
    var v = c.nv++;
    if (c.closed) { c.event = { kind: "panic", msg: "send on closed channel" }; return c; }
    if (c.recvq.length) {
      var r = c.recvq.shift();
      c.got = { r: r, v: v, ok: true };
      c.event = { kind: "handoff", v: v, r: r };
    } else if (c.buf.length < c.cap) {
      c.buf.push(v);
      c.event = { kind: "buffered", v: v };
    } else {
      c.sendq.push(v);
      c.event = { kind: "send-blocked", v: v };
    }
    return c;
  }

  // v, ok := <-ch, from a new receiving goroutine.
  function chanRecv(c0) {
    var c = copy(c0);
    var r = c.nr++;
    if (c.buf.length) {
      var v = c.buf.shift();
      var refill = c.sendq.length ? c.sendq.shift() : null;
      if (refill != null) c.buf.push(refill);
      c.got = { r: r, v: v, ok: true };
      c.event = { kind: "from-buffer", v: v, r: r, refill: refill };
    } else if (c.sendq.length) {
      var s = c.sendq.shift();
      c.got = { r: r, v: s, ok: true };
      c.event = { kind: "from-sender", v: s, r: r };
    } else if (c.closed) {
      c.got = { r: r, v: 0, ok: false };
      c.event = { kind: "closed-recv", r: r };
    } else {
      c.recvq.push(r);
      c.event = { kind: "recv-blocked", r: r };
    }
    return c;
  }

  function chanClose(c0) {
    var c = copy(c0);
    if (c.closed) { c.event = { kind: "panic", msg: "close of closed channel" }; return c; }
    c.closed = true;
    var woke = c.recvq.slice();
    var panicked = c.sendq.slice();
    c.recvq = [];
    c.sendq = [];
    c.event = { kind: "closed", woke: woke, panicked: panicked };
    return c;
  }

  var model = { chanNew: chanNew, chanSend: chanSend, chanRecv: chanRecv, chanClose: chanClose };
  if (typeof module === "object" && module.exports) module.exports = model;
  if (typeof window === "undefined") return;
  var I = window.Illo;

  // ---- gmp: desks, threads and queues --------------------------------------

  function g(x, y, name, tone, r) {
    r = r || 15;
    return '<g class="illo-g illo-tone-' + (tone || "blue") + '"><circle cx="' + x + '" cy="' + y + '" r="' + r + '"/>' +
      I.text(x, y + 4, name, "illo-g__text", "middle") + "</g>";
  }

  function slot(x, y, r) {
    return '<circle class="illo-gslot" cx="' + x + '" cy="' + y + '" r="' + (r || 15) + '"/>';
  }

  function tone(st, name, base) { return st.hot && st.hot.indexOf(name) >= 0 ? "orange" : base; }

  function sched(st, label) {
    var out = [];
    out.push(I.text(40, 30, "global run queue", "illo-small"));
    for (var i = 0; i < 6; i++) {
      var gx = 190 + i * 40;
      out.push(st.global[i] ? g(gx, 26, st.global[i], tone(st, st.global[i], "blue")) : slot(gx, 26));
    }
    st.ps.forEach(function (p, k) {
      var x = 30 + k * 350;
      var y = 64;
      out.push(I.box(x, y, 320, 156, { tone: "muted", rx: 12 }));
      out.push(I.text(x + 14, y + 22, p.name + "  (a desk: scheduling context)", "illo-box__text"));
      out.push(I.box(x + 14, y + 36, 74, 48, { tone: p.mHot ? "orange" : "blue", text: p.m, sub: "OS thread", mono: true }));
      out.push(I.arrow(x + 88, y + 60, x + 112, y + 60, "illo-tone-blue"));
      out.push(p.run ? g(x + 132, y + 60, p.run, tone(st, p.run, "green"), 19) : slot(x + 132, y + 60, 19));
      out.push(I.text(x + 132, y + 96, "running", "illo-index", "middle"));
      out.push(p.next ? g(x + 210, y + 60, p.next, tone(st, p.next, "blue")) : slot(x + 210, y + 60));
      out.push(I.text(x + 210, y + 96, "runnext", "illo-index", "middle"));
      for (var j = 0; j < 6; j++) {
        var qx = x + 30 + j * 40;
        out.push(p.q[j] ? g(qx, y + 124, p.q[j], tone(st, p.q[j], "blue")) : slot(qx, y + 124));
      }
      out.push(I.text(x + 284, y + 128, "local", "illo-index", "middle"));
      out.push(I.text(x + 284, y + 140, "queue", "illo-index", "middle"));
    });
    out.push(I.text(40, 250, "parked: waiting on a channel", "illo-small"));
    st.parked.forEach(function (n, i) { out.push(g(60 + i * 40, 276, n, tone(st, n, "muted"))); });
    out.push(I.text(380, 250, "in a system call, without a P", "illo-small"));
    if (st.syscall) {
      out.push(I.box(380, 260, 74, 40, { tone: "orange", text: st.syscall.m, mono: true }));
      out.push(g(480, 280, st.syscall.g, "orange"));
      out.push(I.text(504, 284, "blocked in the kernel", "illo-index"));
    }
    if (st.steal) out.push(I.arrow(270, st.steal, 455, st.steal, "illo-tone-orange", true));
    return I.svg(720, 310, label, out.join(""), "illo__svg--scene");
  }

  function gmp(el) {
    var steps = [
      {
        say: "GOMAXPROCS=2 means two desks (Ps). A thread (M) can run Go code only while it sits at a desk. Each desk keeps its own queue of runnable goroutines (Gs), so most scheduling takes no global lock.",
        st: { global: ["G8"], ps: [{ name: "P0", m: "M0", run: "G1", q: ["G3", "G4", "G5"] }, { name: "P1", m: "M1", run: "G2", q: ["G6"] }], parked: [] },
      },
      {
        say: "G1 runs go f(). The new goroutine G7 goes into P0's runnext slot, so it runs next on the same desk with warm caches.",
        st: { global: ["G8"], hot: ["G7"], ps: [{ name: "P0", m: "M0", run: "G1", next: "G7", q: ["G3", "G4", "G5"] }, { name: "P1", m: "M1", run: "G2", q: ["G6"] }], parked: [] },
      },
      {
        say: "G1 blocks on a channel receive. It's parked off the desk, costing only its small stack, and M0 picks up G7 from runnext. The thread never blocked.",
        st: { global: ["G8"], hot: ["G1", "G7"], ps: [{ name: "P0", m: "M0", run: "G7", q: ["G3", "G4", "G5"] }, { name: "P1", m: "M1", run: "G2", q: ["G6"] }], parked: ["G1"] },
      },
      {
        say: "G2 enters a long system call, and its thread M1 is stuck in the kernel with it. The runtime hands P1 to another thread, M2, which carries on with G6. GOMAXPROCS caps desks, not threads.",
        st: { global: ["G8"], hot: ["M1", "G6"], ps: [{ name: "P0", m: "M0", run: "G7", q: ["G3", "G4", "G5"] }, { name: "P1", m: "M2", mHot: true, run: "G6", q: [] }], parked: ["G1"], syscall: { m: "M1", g: "G2" } },
      },
      {
        say: "P1 runs out of work, so it steals half of P0's local queue: work stealing. Both desks stay busy without anyone handing out work.",
        st: { global: ["G8"], hot: ["G3", "G4"], steal: 188, ps: [{ name: "P0", m: "M0", run: "G7", q: ["G5"] }, { name: "P1", m: "M2", run: "G3", q: ["G4"] }], parked: ["G1"], syscall: { m: "M1", g: "G2" } },
      },
      {
        say: "Every 61st scheduling tick a desk checks the global queue first, so goroutines waiting there can't starve. P0 picks up G8.",
        st: { global: [], hot: ["G8"], ps: [{ name: "P0", m: "M0", run: "G8", q: ["G5"] }, { name: "P1", m: "M2", run: "G3", q: ["G4"] }], parked: ["G1"], syscall: { m: "M1", g: "G2" } },
      },
    ];
    I.stepper(el, {
      steps: steps.map(function (s) { return { say: s.say, draw: function () { return sched(s.st, s.say); } }; }),
    });
  }

  // ---- chan: a conveyor with a few slots -----------------------------------

  function chanSandbox(el) {
    var ui = I.sandbox(el,
      I.select("cap", "make(chan int,", [["0", "0)  unbuffered"], ["1", "1)"], ["3", "3)", true]]) +
      I.btn("send", "ch <- v", true) + I.btn("recv", "v, ok := <-ch", true) + I.btn("close", "close(ch)") + I.btn("reset", "Reset"));
    var sel = el.querySelector("select");
    var c = chanNew(3);

    function draw() {
      var out = [];
      var ev = c.event || {};
      out.push(I.text(40, 24, "senders waiting (sendq)", "illo-small"));
      c.sendq.slice(0, 5).forEach(function (v, i) { out.push(I.mini(60 + i * 30, 70, { tone: "orange", mood: "wait", label: "v" + v })); });
      out.push(I.text(680, 24, "receivers waiting (recvq)", "illo-small", "end"));
      c.recvq.slice(0, 5).forEach(function (r, i) { out.push(I.mini(660 - i * 30, 70, { tone: "blue", mood: "wait", label: "r" + r })); });

      // The belt
      var n = Math.max(c.cap, 1);
      var sw = 64;
      var bx = 360 - (n * (sw + 8)) / 2;
      out.push('<rect class="illo-belt" x="' + (bx - 24) + '" y="138" width="' + (n * (sw + 8) + 40) + '" height="12" rx="6"/>');
      for (var i = 0; i < n; i++) {
        var x = bx + i * (sw + 8);
        if (c.cap === 0) {
          out.push('<rect class="illo-slot" x="' + x + '" y="84" width="' + sw + '" height="52" rx="8"/>');
          out.push(I.text(x + sw / 2, 116, "hand-off", "illo-index", "middle"));
        } else if (c.buf[i] != null) {
          out.push(I.cell(x, 84, sw, 52, { text: "v" + c.buf[i], kind: ev.kind === "buffered" && i === c.buf.length - 1 ? "new" : null }));
        } else {
          out.push('<rect class="illo-slot" x="' + x + '" y="84" width="' + sw + '" height="52" rx="8"/>');
        }
      }
      out.push(I.text(360, 176, c.cap === 0 ? "no buffer: a send waits for a receiver, and the value goes stack to stack"
        : "ring buffer, cap " + c.cap + ", len " + c.buf.length, "illo-small", "middle"));
      out.push(I.arrow(200, 112, bx - 30, 112, "illo-tone-muted"));
      out.push(I.arrow(bx + n * (sw + 8) + 22, 112, 520, 112, "illo-tone-muted"));
      if (c.closed) {
        out.push('<g class="illo-tone-red"><rect class="illo-box illo-box--solid" x="300" y="190" width="120" height="26" rx="6"/>' +
          I.text(360, 207, "closed", "illo-box__text", "middle") + "</g>");
      }
      if (c.got) {
        out.push(I.text(680, 206, "r" + c.got.r + " got " + (c.got.ok ? "v" + c.got.v + ", ok=true" : "0, ok=false"), "illo-small illo-mono", "end"));
      }
      ui.stage.innerHTML = I.svg(720, 226, "A channel with capacity " + c.cap + ".", out.join(""));
      ui.readout.innerHTML = I.readout([["len", String(c.buf.length)], ["cap", String(c.cap)], ["sendq", String(c.sendq.length)], ["recvq", String(c.recvq.length)], ["closed", String(c.closed)]]);

      var says = {
        "buffered": "There was room on the belt, so the sender dropped v" + ev.v + " and moved on without waiting.",
        "send-blocked": c.cap === 0 ? "No receiver is waiting, so the sender parks in sendq until one arrives." : "The belt is full, so the sender parks in sendq until a receiver makes room.",
        "handoff": "A receiver was already waiting, so v" + ev.v + " went straight to r" + ev.r + ": copied from one goroutine's stack to the other's.",
        "from-buffer": "r" + ev.r + " took v" + ev.v + " from the front of the belt" + (ev.refill != null ? ", and the first waiting sender's v" + ev.refill + " moved onto the freed slot." : "."),
        "from-sender": "No buffer, so r" + ev.r + " took v" + ev.v + " directly from the waiting sender, who can now continue.",
        "recv-blocked": "Nothing to take, so the receiver parks in recvq until a value arrives or the channel closes.",
        "closed-recv": "The channel is closed and empty, so the receive returns at once with the zero value and ok=false.",
        "closed": "close(ch) means no more values. " + (ev.woke && ev.woke.length ? "Every waiting receiver woke with ok=false. " : "") +
          (ev.panicked && ev.panicked.length ? "The waiting senders panicked: send on closed channel." : "Values already on the belt can still be received."),
        "panic": "panic: " + ev.msg + ".",
      };
      ui.say.textContent = says[ev.kind] || "Press send and receive in any order. Try a full belt, an empty one, and close with goroutines waiting.";
      ui.say.classList.toggle("is-alert", ev.kind === "panic" || !!(ev.panicked && ev.panicked.length));
    }

    el.addEventListener("click", function (e) {
      var b = e.target.closest("[data-act]");
      if (!b) return;
      var act = b.getAttribute("data-act");
      if (act === "send") c = chanSend(c);
      if (act === "recv") c = chanRecv(c);
      if (act === "close") c = chanClose(c);
      if (act === "reset") c = chanNew(Number(sel.value));
      draw();
    });
    sel.addEventListener("change", function () { c = chanNew(Number(sel.value)); draw(); });
    draw();
  }

  I.register("gmp", gmp);
  I.register("chan", chanSandbox);
})();
