/* Day 1 illustrations: integers wrap like an odometer, errors wrap like
 * envelopes. */
(function () {
  "use strict";

  // ---- Model ---------------------------------------------------------------

  // int8 arithmetic as Go defines it: two's complement, wraps, never panics.
  function wrap8(v) {
    return ((v + 128) % 256 + 256) % 256 - 128;
  }

  function bits8(v) {
    var u = v & 0xff;
    var out = [];
    for (var i = 7; i >= 0; i--) out.push((u >> i) & 1);
    return out;
  }

  var model = { wrap8: wrap8, bits8: bits8 };
  if (typeof module === "object" && module.exports) module.exports = model;
  if (typeof window === "undefined") return;
  var I = window.Illo;

  // ---- int-wrap: an int8 odometer -----------------------------------------

  function dial(v, crossed) {
    var cx = 170;
    var cy = 156;
    var r = 112;
    var out = [];
    function pt(u, rr) {
      var a = (u / 256) * 2 * Math.PI;
      return [cx + Math.sin(a) * rr, cy - Math.cos(a) * rr];
    }
    out.push('<circle class="illo-dial" cx="' + cx + '" cy="' + cy + '" r="' + r + '"/>');
    for (var u = 0; u < 256; u += 16) {
      var a = pt(u, r - 4);
      var b = pt(u, r - 14);
      out.push('<line class="illo-tick" x1="' + a[0] + '" y1="' + a[1] + '" x2="' + b[0] + '" y2="' + b[1] + '"/>');
    }
    [[0, "0"], [32, "32"], [64, "64"], [96, "96"], [127, "127"], [128, "−128"], [160, "−96"], [192, "−64"], [224, "−32"]]
      .forEach(function (l) {
        var p = pt(l[0] === 127 ? 118 : l[0] === 128 ? 138 : l[0], r - 30);
        out.push(I.text(p[0], p[1] + 4, l[1], "illo-dial__label", "middle"));
      });
    // The seam between 127 and -128.
    var s1 = pt(128, r + 6);
    var s2 = pt(128, r - 20);
    out.push('<g class="illo-tone-red"><line class="illo-seam" x1="' + s1[0] + '" y1="' + s1[1] + '" x2="' + s2[0] + '" y2="' + s2[1] + '"/>' +
      I.text(cx, cy + r + 24, "127 + 1 wraps to −128", "illo-seam__label" + (crossed ? " is-hot" : ""), "middle") + "</g>");
    var tip = pt(v & 0xff, r - 44);
    out.push('<g class="illo-tone-green"><line class="illo-needle" x1="' + cx + '" y1="' + cy + '" x2="' + tip[0] + '" y2="' + tip[1] + '"/>' +
      '<circle class="illo-needle__hub" cx="' + cx + '" cy="' + cy + '" r="7"/>' +
      '<circle class="illo-needle__tip" cx="' + tip[0] + '" cy="' + tip[1] + '" r="5"/></g>');
    return out.join("");
  }

  function bitRow(v) {
    var b = bits8(v);
    var x0 = 360;
    var y = 70;
    var w = 38;
    var out = [I.text(x0, y - 16, "the same int8 in memory: 8 bits, two's complement", "illo-small")];
    b.forEach(function (bit, i) {
      out.push(I.box(x0 + i * (w + 4), y, w, 44, {
        tone: i === 0 ? "orange" : "muted", text: String(bit), mono: true, solid: bit === 1,
      }));
    });
    out.push(I.text(x0 + w / 2, y + 62, "sign bit", "illo-small", "middle"));
    out.push(I.text(x0, y + 104, "x == " + v + ",  hex 0x" + ("0" + (v & 0xff).toString(16)).slice(-2), "illo-small"));
    out.push(I.text(x0, y + 128, "int64 is the same wheel with 2⁶⁴ positions:", "illo-small"));
    out.push(I.text(x0, y + 146, "MaxInt64 + 1 == MinInt64", "illo-small illo-mono"));
    return out.join("");
  }

  function intWrap(el) {
    var ui = I.sandbox(el,
      I.btn("dec", "x--") + I.btn("inc", "x++", true) + I.btn("add10", "x += 10") + I.btn("max", "x = 127") + I.btn("zero", "x = 0"));
    var v = 120;
    var last = null;

    function draw() {
      ui.stage.innerHTML = I.svg(720, 300, "An int8 dial at " + v + ". The seam between 127 and −128 is where it wraps.",
        dial(v, last === "wrapped") + bitRow(v), "illo__svg--scene");
      ui.readout.innerHTML = I.readout([["var x int8 =", String(v)], ["bits", bits8(v).join("")]]);
      if (last === "wrapped") {
        ui.say.textContent = "The needle crossed the seam: the result wrapped around. Go defines this. No panic, no trap, no undefined behavior.";
      } else {
        ui.say.textContent = "Walk the needle toward 127, then step past it. Run-time integer arithmetic in Go rolls over like an odometer.";
      }
    }

    el.addEventListener("click", function (e) {
      var b = e.target.closest("[data-act]");
      if (!b) return;
      var act = b.getAttribute("data-act");
      var before = v;
      var raw = v;
      if (act === "inc") raw = v + 1;
      if (act === "dec") raw = v - 1;
      if (act === "add10") raw = v + 10;
      if (act === "max") raw = 127;
      if (act === "zero") raw = 0;
      v = wrap8(raw);
      last = raw !== v ? "wrapped" : before === v ? null : "moved";
      draw();
    });
    draw();
  }

  // ---- error-wrap: envelopes inside envelopes -----------------------------

  var WRAP_CODE = [
    "err := money.ErrOverflow                       // a sentinel",
    'err = fmt.Errorf("adding fee: %w", err)',
    'err = fmt.Errorf("posting entry 42: %w", err)',
    "errors.Is(err, money.ErrOverflow)              // true",
    "err == money.ErrOverflow                       // false",
    'err = fmt.Errorf("posting entry 42: %v", err)  // %v: cause gone',
  ];

  // layers: wrap messages from outer to inner. core: the sentinel card, or a
  // plain note when %v flattened it.
  function envelopes(layers, o) {
    o = o || {};
    var out = [];
    var x = 70;
    var y = 16;
    var w = 580;
    var h = 230;
    layers.forEach(function (msg, i) {
      out.push('<g class="illo-tone-' + (i === 0 && o.outerTone ? o.outerTone : "blue") + '">' +
        '<rect class="illo-envelope" x="' + x + '" y="' + y + '" width="' + w + '" height="' + h + '" rx="10"/>' +
        '<path class="illo-envelope__flap" d="M' + (x + 10) + " " + (y + 4) + " L" + (x + w / 2) + " " + (y + 26) + " L" + (x + w - 10) + " " + (y + 4) + '"/>' +
        I.text(x + 16, y + 44, msg, "illo-envelope__msg") +
        I.text(x + w - 16, y + 44, o.flat && i === 0 ? "*errors.errorString" : "*fmt.wrapError", "illo-small illo-mono", "end") +
        "</g>");
      x += 42;
      y += 56;
      w -= 84;
      h -= 72;
    });
    var cw = 210;
    var ch = 58;
    var cx = 360 - cw / 2;
    var cy = Math.min(y + 10, 186);
    if (o.flat) {
      out.push(I.box(cx, cy, cw, ch, { tone: "muted", text: "just text", sub: "no Unwrap, no cause", dashed: true }));
    } else if (o.core !== false) {
      out.push(I.box(cx, cy, cw, ch, { tone: "red", text: "ErrOverflow", sub: "the original value", solid: true }));
    }
    if (o.walk) {
      var ys = [36, 92, 148];
      for (var i = 0; i < layers.length; i++) {
        out.push(I.arrow(690, ys[i] + 6, 690, ys[i] + 46, "illo-tone-green"));
        out.push(I.text(698, ys[i] + 32, i < layers.length - 1 ? "Unwrap()" : "== ?", "illo-small illo-mono"));
      }
      out.push(I.check(690, cy + ch / 2 + 4));
    }
    if (o.outerOnly) out.push(I.cross(690, 40));
    if (o.flat) out.push(I.cross(690, cy + ch / 2));
    return I.svg(740, 262, o.label || "Nested error envelopes", out.join(""), "illo__svg--scene");
  }

  function errorWrap(el) {
    I.stepper(el, {
      code: WRAP_CODE,
      steps: [
        { line: 0, say: "A sentinel is one package-level value. Here it's the whole error.",
          draw: function () { return envelopes([], { label: "The ErrOverflow card on its own" }); } },
        { line: 1, say: "%w puts the original inside a new envelope with more context on the outside. The original is still in there.",
          draw: function () { return envelopes(["adding fee: …"], { label: "ErrOverflow inside one envelope" }); } },
        { line: 2, say: "Each layer of the call stack can add its own envelope. The message reads outside-in: posting entry 42: adding fee: overflow.",
          draw: function () { return envelopes(["posting entry 42: …", "adding fee: …"], { label: "ErrOverflow inside two envelopes" }); } },
        { line: 3, say: "errors.Is opens envelope after envelope with Unwrap and compares what it finds with ==. It reaches the card: true.",
          draw: function () { return envelopes(["posting entry 42: …", "adding fee: …"], { walk: true, label: "errors.Is unwraps each layer and finds ErrOverflow" }); } },
        { line: 4, say: "== only looks at the outermost envelope, which isn't the sentinel. That's why == breaks as soon as anyone wraps.",
          draw: function () { return envelopes(["posting entry 42: …", "adding fee: …"], { outerOnly: true, outerTone: "red", label: "== compares only the outer envelope: false" }); } },
        { line: 5, say: "%v copies the message as text into a fresh error. It reads the same, but there's no card inside any more, so errors.Is finds nothing.",
          draw: function () { return envelopes(["posting entry 42: …"], { flat: true, label: "With %v only text is left inside" }); } },
      ],
    });
  }

  I.register("int-wrap", intWrap);
  I.register("error-wrap", errorWrap);
})();
