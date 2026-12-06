/* Day 9 illustrations: why retries need jitter, and a circuit breaker's
 * three states. */
(function () {
  "use strict";

  // ---- Model: when do retries land? -----------------------------------------

  function rng(seed) {
    var a = seed >>> 0;
    return function () {
      a = (a + 0x6d2b79f5) >>> 0;
      var t = a;
      t = Math.imul(t ^ (t >>> 15), t | 1);
      t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
      return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
    };
  }

  // Attempt times (ms) for n clients that all fail at t=0 and retry up to
  // attempts-1 times. Each call takes callMs. Sleep before retry k (k from 0):
  // immediate: 0; exponential: base<<k capped at maxWait; jitter: uniform in
  // [0, that ceiling), as in the course's backoff.
  function retryTimes(mode, n, o) {
    var r = rng(o.seed);
    var out = [];
    for (var c = 0; c < n; c++) {
      var t = 0;
      var times = [0];
      for (var k = 0; k < o.attempts - 1; k++) {
        var ceiling = Math.min(o.base * Math.pow(2, k), o.maxWait);
        var sleep = mode === "immediate" ? 0 : mode === "exponential" ? ceiling : r() * ceiling;
        t += o.callMs + sleep;
        times.push(t);
      }
      out.push(times);
    }
    return out;
  }

  function peak(times, bucket) {
    var counts = {};
    var best = 0;
    times.forEach(function (ts) {
      ts.forEach(function (t, i) {
        if (i === 0) return;
        var b = Math.floor(t / bucket);
        counts[b] = (counts[b] || 0) + 1;
        best = Math.max(best, counts[b]);
      });
    });
    return { counts: counts, peak: best };
  }

  var model = { rng: rng, retryTimes: retryTimes, peak: peak };
  if (typeof module === "object" && module.exports) module.exports = model;
  if (typeof window === "undefined") return;
  var I = window.Illo;

  // ---- jitter sandbox ---------------------------------------------------------

  var OPTS = { base: 100, maxWait: 1000, attempts: 3, callMs: 20 };
  var N = 24;
  var WINDOW = 500;
  var BUCKET = 20;

  function jitter(el) {
    var ui = I.sandbox(el,
      I.select("mode", "Retry policy", [["immediate", "retry immediately"], ["exponential", "exponential backoff"], ["jitter", "exponential + full jitter", true]]) +
      I.btn("roll", "Re-roll the dice"));
    var seed = 7;

    function draw() {
      var mode = el.querySelector("select").value;
      var times = retryTimes(mode, N, { base: OPTS.base, maxWait: OPTS.maxWait, attempts: OPTS.attempts, callMs: OPTS.callMs, seed: seed });
      var pk = peak(times, BUCKET);
      var X0 = 70;
      var X1 = 700;
      function sx(t) { return X0 + Math.min(t, WINDOW) / WINDOW * (X1 - X0); }
      var out = [];
      out.push(I.text(X0, 16, N + " clients hit the same blip at t = 0, then retry (3 attempts each)", "illo-small"));
      times.forEach(function (ts, c) {
        var y = 30 + c * 6.2;
        ts.forEach(function (t, i) {
          if (t > WINDOW) return;
          out.push('<circle class="illo-dot ' + (i === 0 ? "is-first" : "is-retry") + '" cx="' + sx(t) + '" cy="' + y + '" r="2.4"/>');
        });
      });
      // Load on the bank per bucket.
      var baseY = 300;
      var maxH = 100;
      out.push(I.text(X0, 196, "retries arriving at the bank, per " + BUCKET + " ms", "illo-small"));
      for (var b = 0; b * BUCKET < WINDOW; b++) {
        var cnt = pk.counts[b] || 0;
        if (!cnt) continue;
        var h = Math.min(maxH, cnt / N * maxH);
        out.push('<rect class="illo-bar' + (cnt === pk.peak ? " is-peak" : "") + '" x="' + (sx(b * BUCKET) + 1) + '" y="' + (baseY - h) + '" width="' + ((X1 - X0) / (WINDOW / BUCKET) - 2) + '" height="' + h + '" rx="2"/>');
      }
      out.push('<line class="illo-grid" x1="' + X0 + '" y1="' + baseY + '" x2="' + X1 + '" y2="' + baseY + '"/>');
      for (var t = 0; t <= WINDOW; t += 100) out.push(I.text(sx(t), baseY + 16, t + " ms", "illo-index", "middle"));
      ui.stage.innerHTML = I.svg(720, 324, "Retry times for " + N + " clients under " + mode + ".", out.join(""));
      ui.readout.innerHTML = I.readout([["busiest " + BUCKET + " ms", pk.peak + " retries"], ["of", (N * (OPTS.attempts - 1)) + " retries in all"]]);
      ui.say.textContent = {
        immediate: "Everyone retries at the same instant, twice: a blip becomes a thundering herd that can keep the bank down.",
        exponential: "Backoff widens the gaps, but every client still waits exactly as long as the others, so the herd just arrives later, together.",
        jitter: "Full jitter picks a random wait in [0, ceiling). The same retries spread out, and the bank sees a trickle instead of a wall.",
      }[mode];
      el.querySelector('[data-act="roll"]').disabled = mode !== "jitter";
    }

    el.addEventListener("change", draw);
    el.addEventListener("click", function (e) {
      if (e.target.closest('[data-act="roll"]')) { seed = (seed * 31 + 11) % 100003; draw(); }
    });
    draw();
  }

  // ---- breaker stepper ---------------------------------------------------------

  var S = {
    closed: [80, 200, "Closed", "calls flow", "green"],
    open: [480, 200, "Open", "reject at once", "red"],
    half: [280, 40, "Half-open", "one probe call", "orange"],
  };

  function breaker(active, hot, info) {
    var out = [];
    function edge(id, x1, y1, x2, y2, label, lx, ly) {
      out.push(I.arrow(x1, y1, x2, y2, hot === id ? "illo-tone-orange" : "illo-tone-muted"));
      out.push(I.text(lx, ly, label, "illo-small" + (hot === id ? " illo-text-orange" : ""), "middle"));
    }
    edge("trip", 242, 236, 476, 236, "failures ≥ threshold", 360, 228);
    edge("cool", 560, 196, 450, 104, "after openFor", 560, 140);
    edge("ok", 280, 104, 170, 196, "probe succeeds", 158, 140);
    edge("fail", 420, 100, 520, 196, "probe fails", 470, 124);
    Object.keys(S).forEach(function (k) {
      var s = S[k];
      out.push(I.box(s[0], s[1], 160, 64, { tone: active === k ? s[4] : "muted", text: s[2], sub: s[3], solid: active === k }));
    });
    info.forEach(function (l, i) { out.push(I.text(680, 40 + i * 20, l, "illo-small illo-mono", "end")); });
    return I.svg(720, 290, "Circuit breaker in state " + active, out.join(""), "illo__svg--scene");
  }

  function breakerSteps(el) {
    var steps = [
      ["closed", null, ["failures 0 / 5"], "Closed: calls go through. Each success resets the failure count; each failure adds one."],
      ["open", "trip", ["failures 5 / 5", "→ Open"], "Five failures in a row: the breaker trips to Open."],
      ["open", null, ["openFor: cooling down", "calls fail fast"], "Open: calls are rejected immediately, without touching the bank. Callers fail fast or move to the backup bank, and the bank gets room to recover."],
      ["half", "cool", ["first caller wins the CAS", "others still rejected"], "When openFor has passed, the first caller wins a compare-and-swap and becomes the single probe. Everyone else is still turned away."],
      ["closed", "ok", ["probe OK", "failures 0 / 5"], "The probe succeeds: back to Closed, failure count reset."],
      ["open", "fail", ["probe failed", "fresh openFor"], "Had the probe failed, the breaker would go straight back to Open for another full cooldown."],
    ];
    I.stepper(el, {
      steps: steps.map(function (s) { return { say: s[3], draw: function () { return breaker(s[0], s[1], s[2]); } }; }),
    });
  }

  I.register("jitter", jitter);
  I.register("breaker", breakerSteps);
})();
