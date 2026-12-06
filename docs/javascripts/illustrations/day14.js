/* Day 14 illustrations: a Go service in a small container, CPU and memory. */
(function () {
  "use strict";
  if (typeof window === "undefined") return;
  var I = window.Illo;

  // ---- cpu-limits ------------------------------------------------------------------

  function cpuLimits(el) {
    var out = [];
    var X0 = 120;
    var X1 = 690;
    var periods = 3;
    var pw = (X1 - X0) / periods;
    function row(y, title, sub, burst, tone) {
      out.push(I.text(20, y + 14, title, "illo-box__text illo-mono"));
      out.push(I.text(20, y + 32, sub, "illo-index"));
      for (var p = 0; p < periods; p++) {
        var x = X0 + p * pw;
        out.push('<rect class="illo-period" x="' + x + '" y="' + y + '" width="' + (pw - 4) + '" height="40" rx="4"/>');
        if (burst) {
          out.push('<g class="illo-tone-red"><rect class="illo-box illo-box--solid" x="' + x + '" y="' + y + '" width="8" height="40" rx="2"/></g>');
          out.push('<rect class="illo-throttled" x="' + (x + 10) + '" y="' + (y + 4) + '" width="' + (pw - 18) + '" height="32" rx="3"/>');
        } else {
          out.push('<g class="illo-tone-' + tone + '"><rect class="illo-box illo-box--solid" x="' + x + '" y="' + (y + 6) + '" width="' + (pw - 6) + '" height="28" rx="3"/></g>');
        }
      }
    }
    out.push(I.text(X0, 22, "a 1-vCPU pod: the kernel allows 100 ms of CPU per 100 ms period", "illo-small"));
    for (var p = 0; p <= periods; p++) out.push(I.text(X0 + p * pw, 132, (p * 100) + " ms", "illo-index", "middle"));
    row(40, "before Go 1.25", "GOMAXPROCS = 64 (host cores)", true);
    out.push(I.text(X0, 98, "64 threads spend the whole quota in ~2 ms, then everything is throttled", "illo-small illo-text-red"));
    row(150, "Go 1.25+", "GOMAXPROCS = 1 (from cgroup)", false, "green");
    out.push(I.text(X0, 216, "one P uses its 100 ms steadily: no throttling cliff", "illo-small illo-text-green"));
    I.figure(el, I.svg(720, 232, "With GOMAXPROCS at the host core count, a 1-CPU pod burns its quota in a burst and is throttled; with GOMAXPROCS from the cgroup it runs steadily.", out.join(""), "illo__svg--scene"),
      "The CPU limit is a budget per 100 ms period. Sized for the host, the runtime spends a period's budget in a burst and every request waits out the rest. Since Go 1.25 <code>GOMAXPROCS</code> follows the container's limit.");
  }

  // ---- memlimit -----------------------------------------------------------------------

  function memlimit(el) {
    var out = [];
    function chart(x0, title, withLimit) {
      var w = 300;
      var top = 40;
      var bot = 240;
      function sy(m) { return bot - (m / 300) * (bot - top); }
      out.push(I.text(x0, 22, title, "illo-box__text"));
      out.push('<line class="illo-limit" x1="' + x0 + '" y1="' + sy(256) + '" x2="' + (x0 + w) + '" y2="' + sy(256) + '"/>');
      out.push(I.text(x0 + w, sy(256) - 6, "container limit 256 MiB", "illo-small illo-text-red", "end"));
      out.push('<line class="illo-live" x1="' + x0 + '" y1="' + sy(140) + '" x2="' + (x0 + w) + '" y2="' + sy(140) + '"/>');
      out.push(I.text(x0 + w, sy(140) + 14, "live heap 140", "illo-small", "end"));
      var d;
      if (withLimit) {
        out.push('<line class="illo-goal" x1="' + x0 + '" y1="' + sy(230) + '" x2="' + (x0 + w) + '" y2="' + sy(230) + '"/>');
        out.push(I.text(x0 + 4, sy(230) - 5, "GOMEMLIMIT 230 (90%)", "illo-small illo-text-green"));
        d = "M" + x0 + " " + sy(140);
        for (var i = 0; i < 6; i++) {
          var xa = x0 + i * 50 + 46;
          d += " L" + xa + " " + sy(228) + " L" + xa + " " + sy(140);
        }
        out.push('<path class="illo-heapline" d="' + d + '"/>');
        out.push(I.text(x0, 268, "the GC runs earlier and more often near the limit;", "illo-small"));
        out.push(I.text(x0, 284, "10% stays free for stacks, page cache, metadata", "illo-small"));
      } else {
        out.push(I.text(x0 + 4, sy(280) - 4, "GOGC goal: 280", "illo-small"));
        d = "M" + x0 + " " + sy(140) + " L" + (x0 + 170) + " " + sy(256);
        out.push('<path class="illo-heapline is-thrash" d="' + d + '"/>');
        out.push(I.cross(x0 + 170, sy(256) - 18));
        out.push(I.text(x0 + 190, sy(256) + 30, "OOMKilled", "illo-small illo-text-red"));
        out.push(I.text(x0, 268, "GOGC=100 lets the heap reach 2 × live = 280 MiB,", "illo-small"));
        out.push(I.text(x0, 284, "past the container limit: the kernel kills the pod", "illo-small"));
      }
    }
    chart(30, "GOGC alone", false);
    chart(390, "GOMEMLIMIT at 90% of memory.max", true);
    I.figure(el, I.svg(720, 296, "With GOGC alone the heap goal exceeds the container limit and the pod is killed; with GOMEMLIMIT the GC keeps the heap under it.", out.join(""), "illo__svg--scene"),
      "<code>GOGC</code> knows nothing about the container. <code>GOMEMLIMIT</code> gives the collector the budget, so it works harder as memory runs short instead of letting the kernel kill the pod.");
  }

  I.register("cpu-limits", cpuLimits);
  I.register("memlimit", memlimit);
})();
