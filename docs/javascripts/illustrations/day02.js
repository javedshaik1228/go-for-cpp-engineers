/* Day 2 illustrations: slices as windows over a shelf of boxes. */
(function () {
  "use strict";

  // ---- Model ---------------------------------------------------------------

  // Capacity after appending one element to a full []int, as Go 1.26 does
  // while the slice is small: a nil slice that doesn't escape starts in a
  // 32-byte stack buffer (cap 4), then capacity doubles up to 256 elements.
  function growCap(cap) {
    return cap === 0 ? 4 : cap * 2;
  }

  // The sandbox state: s := make([]int, 0, startCap), or var s []int for 0.
  function newSandbox(startCap) {
    return { len: 0, cap: startCap, arrays: startCap > 0 ? 1 : 0, copied: 0, old: null, event: null };
  }

  // s = append(s, len(s)). Returns the next state; event says what happened.
  function appendOne(s) {
    if (s.len < s.cap) {
      return {
        len: s.len + 1, cap: s.cap, arrays: s.arrays, copied: s.copied, old: null,
        event: { kind: "write", index: s.len },
      };
    }
    var cap = growCap(s.cap);
    return {
      len: s.len + 1, cap: cap, arrays: s.arrays + 1, copied: s.copied + s.len,
      old: s.cap > 0 ? { len: s.len, cap: s.cap } : null,
      event: { kind: "grow", index: s.len, from: s.cap, to: cap, moved: s.len },
    };
  }

  var model = { growCap: growCap, newSandbox: newSandbox, appendOne: appendOne };
  if (typeof module === "object" && module.exports) module.exports = model;
  if (typeof window === "undefined") return;
  var I = window.Illo;

  // ---- 1. slice-window: one shelf, two windows -----------------------------

  function sliceWindow(el) {
    var cells = I.filled(3, 8, function (i) { return { text: "p" + i }; });
    el.innerHTML =
      '<figure class="illo__figure">' +
      I.scene({
        label: "A backing array of 8 boxes holding p0, p1, p2. Window ps covers boxes 0 to 2 with room to box 7: len 3, cap 8. Window sub covers boxes 1 and 2: len 2, cap 7.",
        shelves: [{ cells: cells, label: "backing array: one allocation, 8 boxes" }],
        windows: [
          { name: "ps", shelf: 0, from: 0, len: 3, cap: 8, tone: "green" },
          { name: "sub := ps[1:3]", shelf: 0, from: 1, len: 2, cap: 7, tone: "orange" },
        ],
      }) +
      "<figcaption>Two windows, one shelf. Each tag is a slice header (pointer, len, cap: 24 bytes). " +
      "Copying a slice copies the tag, never the boxes. The dashed line is spare capacity.</figcaption>" +
      "</figure>";
  }

  // ---- 2. slice-append: sandbox --------------------------------------------

  var MAX_LEN = 32;

  function sliceAppend(el) {
    el.innerHTML =
      '<div class="illo__controls">' +
      '<label class="illo__field">Start with ' +
      '<select class="illo__select">' +
      '<option value="0">var s []int</option>' +
      '<option value="2">make([]int, 0, 2)</option>' +
      '<option value="3">make([]int, 0, 3)</option>' +
      '<option value="5">make([]int, 0, 5)</option>' +
      '<option value="8">make([]int, 0, 8)</option>' +
      "</select></label>" +
      '<button type="button" class="illo__btn illo__btn--primary" data-act="append">s = append(s, x)</button>' +
      '<button type="button" class="illo__btn" data-act="fill">Append until it grows</button>' +
      '<button type="button" class="illo__btn" data-act="reset">Reset</button>' +
      "</div>" +
      '<div class="illo__stage"></div>' +
      '<p class="illo__readout"></p>' +
      '<p class="illo__say" aria-live="polite"></p>';

    var stage = el.querySelector(".illo__stage");
    var readout = el.querySelector(".illo__readout");
    var say = el.querySelector(".illo__say");
    var select = el.querySelector(".illo__select");
    var appendBtn = el.querySelector('[data-act="append"]');
    var fillBtn = el.querySelector('[data-act="fill"]');
    var st = newSandbox(0);

    function draw() {
      var ev = st.event;
      var cells = I.filled(st.len, Math.max(st.cap, 1), function (i) {
        var c = { text: String(i) };
        if (ev && i === ev.index) c.kind = "new";
        else if (ev && ev.kind === "grow") { c.kind = "copied"; c.delay = Math.min(i * 30, 360); }
        return c;
      });
      if (st.cap === 0) cells = [null];
      var shelves = [];
      var windows = [];
      if (st.old) {
        shelves.push({
          faded: true,
          cells: I.filled(st.old.len, st.old.cap, function (i) { return { text: String(i) }; }),
          label: "old array: garbage once nothing points at it",
        });
      }
      shelves.push({
        cells: cells,
        label: st.cap === 0 ? "no array yet: s is nil" : "backing array · cap " + st.cap,
      });
      windows.push({ name: "s", shelf: shelves.length - 1, from: 0, len: st.len, cap: st.cap, tone: "green" });
      stage.innerHTML = I.scene({
        slots: Math.max(st.cap, 8),
        label: "Slice s: len " + st.len + ", cap " + st.cap + ".",
        shelves: shelves,
        windows: st.cap === 0 ? [] : windows,
      });

      readout.innerHTML =
        "<span>len <b>" + st.len + "</b></span><span>cap <b>" + st.cap + "</b></span>" +
        "<span>arrays allocated <b>" + st.arrays + "</b></span><span>elements copied <b>" + st.copied + "</b></span>";

      if (!ev) {
        say.textContent = st.cap === 0
          ? "s is nil: no array at all. append still works on it."
          : "An empty window over a shelf with room for " + st.cap + ". Press append.";
      } else if (ev.kind === "write") {
        var left = st.cap - st.len;
        say.textContent = "There was room, so append wrote into box " + ev.index +
          " and the tag's len went up. No allocation. " + (left === 0 ? "The shelf is now full." : left + " left.");
      } else if (ev.from === 0) {
        say.textContent = "s was nil, so append allocated a first array with room for " + ev.to + ".";
      } else {
        say.textContent = "No room: append built a new shelf twice as long (" + ev.to + "), copied " + ev.moved +
          " boxes across, then wrote box " + ev.index + ". Anything still holding the old tag keeps the old shelf.";
      }
      var atMax = st.len >= MAX_LEN;
      appendBtn.disabled = atMax;
      fillBtn.disabled = atMax;
      if (atMax) {
        say.textContent = "From here the pattern goes on: 64, 128, 256, then gentler growth (512, 848, 1280…), " +
          "rounded up to the allocator's size classes.";
      }
    }

    el.addEventListener("click", function (e) {
      var btn = e.target.closest("[data-act]");
      if (!btn) return;
      var act = btn.getAttribute("data-act");
      if (act === "append") st = appendOne(st);
      if (act === "fill") {
        do { st = appendOne(st); } while (st.event.kind === "write" && st.len < MAX_LEN);
      }
      if (act === "reset") st = newSandbox(Number(select.value));
      draw();
    });
    select.addEventListener("change", function () {
      st = newSandbox(Number(select.value));
      draw();
    });
    draw();
  }

  // ---- 3. slice-alias: step-through of the withFee bug -------------------

  var ALIAS_CODE = [
    "base := make([]Posting, 2, 8)  // two postings, room for six more",
    'a := withFee(base, fee(-300))   // return append(ps, fee)',
    "b := withFee(base, fee(-1))",
    "fmt.Println(a[2], b[2])         // {fees -1} {fees -1}",
    "// fix: return append(ps[:len(ps):len(ps)], fee)",
  ];

  function aliasSteps() {
    var p = function (i) { return { text: "p" + i }; };
    function shelf(extra) {
      var cells = I.filled(2, 8, p);
      if (extra) cells[2] = extra;
      return cells;
    }
    var base = { name: "base", shelf: 0, from: 0, len: 2, cap: 8, tone: "blue" };
    return [
      {
        line: 0,
        say: "base is a window over two boxes on a shelf of eight. Six boxes of room sit behind it.",
        sc: { shelves: [{ cells: shelf(), label: "base's backing array" }], windows: [base] },
      },
      {
        line: 1,
        say: "withFee gets a copy of base's tag. append sees room, writes the fee into box 2, and returns a longer tag: a. No copy was made.",
        sc: {
          shelves: [{ cells: shelf({ text: "fee", sub: "−300", kind: "new" }), label: "still one shelf" }],
          windows: [base, { name: "a", shelf: 0, from: 0, len: 3, cap: 8, tone: "green" }],
        },
      },
      {
        line: 2,
        say: "base still says len 2, so the second append finds box 2 free too, and writes over a's fee.",
        sc: {
          shelves: [{ cells: shelf({ text: "fee", sub: "−1", kind: "over", was: "−300" }), label: "still one shelf" }],
          windows: [
            base,
            { name: "a", shelf: 0, from: 0, len: 3, cap: 8, tone: "green" },
            { name: "b", shelf: 0, from: 0, len: 3, cap: 8, tone: "orange" },
          ],
        },
      },
      {
        line: 3,
        say: "a and b are two windows over the same boxes, so a[2] and b[2] are the same box: both read −1. base looks untouched, which hides the bug.",
        sc: {
          shelves: [{ cells: shelf({ text: "fee", sub: "−1", kind: "hot" }), label: "a[2] and b[2] are the same box" }],
          windows: [
            base,
            { name: "a", shelf: 0, from: 0, len: 3, cap: 8, tone: "green" },
            { name: "b", shelf: 0, from: 0, len: 3, cap: 8, tone: "orange" },
          ],
        },
      },
      {
        line: 4,
        say: "The fix caps the window at its length (cap == len). With no room, each append builds its own shelf, so a and b can't touch.",
        sc: {
          shelves: [
            { cells: I.filled(2, 8, p), label: "base's array, unchanged" },
            { cells: [p(0), p(1), { text: "fee", sub: "−300", kind: "new" }, null], label: "a's own array" },
            { cells: [p(0), p(1), { text: "fee", sub: "−1", kind: "new" }, null], label: "b's own array" },
          ],
          slots: 8,
          windows: [
            { name: "base", shelf: 0, from: 0, len: 2, cap: 8, tone: "blue" },
            { name: "a", shelf: 1, from: 0, len: 3, cap: 4, tone: "green" },
            { name: "b", shelf: 2, from: 0, len: 3, cap: 4, tone: "orange" },
          ],
        },
      },
    ];
  }

  function sliceAlias(el) {
    I.stepper(el, {
      code: ALIAS_CODE,
      steps: aliasSteps().map(function (s) {
        return { line: s.line, say: s.say, draw: function () { s.sc.label = s.say; return I.scene(s.sc); } };
      }),
    });
  }

  function comicPanels() {
    var p1 = I.svg(200, 140, "A developer at a laptop shipping a one-line change: append ps, fee.",
      I.text(10, 18, "Fri 16:02", "illo-stamp") +
      I.person(46, 64, "calm") +
      I.laptop(84, 44, 104, [{ t: "func withFee(…) {" }, { t: " return append(" }, { t: "  ps, fee)", tone: "green" }]));

    var mini = "";
    for (var i = 0; i < 6; i++) {
      var x = 18 + i * 20;
      mini += i < 2
        ? '<rect class="illo-crate__body" x="' + x + '" y="40" width="16" height="16" rx="3"/>'
        : '<rect class="illo-slot" x="' + x + '" y="40" width="16" height="16" rx="3"/>';
    }
    var p2 = I.svg(200, 140, "One base entry with spare capacity is used twice: for merchant A, then merchant B.",
      I.text(10, 18, "batch job", "illo-stamp") +
      '<g class="illo-tone-blue"><rect class="illo-frame" x="14" y="36" width="44" height="24" rx="5"/></g>' + mini +
      '<rect class="illo-plank" x="12" y="59" width="124" height="4" rx="2"/>' +
      I.text(18, 80, "base: len 2, cap 8", "illo-small") +
      '<path class="illo-arrow" d="M70 90 C70 110 40 112 40 124"/><path class="illo-arrow" d="M70 90 C70 110 130 112 130 124"/>' +
      '<g class="illo-tone-green"><rect class="illo-tag" x="12" y="114" width="62" height="22" rx="6"/></g>' +
      I.text(43, 129, "merchant A", "illo-tag-meta", "middle") +
      '<g class="illo-tone-orange"><rect class="illo-tag" x="100" y="114" width="62" height="22" rx="6"/></g>' +
      I.text(131, 129, "merchant B", "illo-tag-meta", "middle"));

    var p3 = I.svg(200, 140, "Reconciliation fails: merchant A was charged a fee of minus 1 instead of minus 300.",
      I.text(10, 18, "Mon 09:10", "illo-stamp") +
      I.laptop(10, 34, 116, [{ t: "reconcile: FAIL", tone: "red" }, { t: "A fee     −1", tone: "red" }, { t: "want    −300" }, { t: "diff     299" }]) +
      I.person(160, 66, "worried"));

    var p4 = I.svg(200, 140, "The fix: cap the slice at its length before append. A green check mark.",
      I.text(10, 18, "the fix", "illo-stamp") +
      I.person(46, 64, "happy") +
      I.laptop(84, 44, 104, [{ t: "return append(" }, { t: " ps[:len(ps):" }, { t: "    len(ps)], fee)", tone: "green" }]) +
      '<g class="illo-check"><circle cx="176" cy="26" r="13"/><path d="M169 26 l5 5 l9 -10"/></g>');

    return [
      { svg: p1, cap: "Friday afternoon, <code>withFee</code> ships. It's one line: <code>append(ps, fee)</code>." },
      { svg: p2, cap: "A batch job builds a base entry with <code>make([]Posting, 2, 8)</code> to save allocations, then adds a fee for merchant A and one for merchant B." },
      { svg: p3, cap: "Monday's reconciliation fails. Merchant A was charged −1, not −300: B's append wrote over A's fee." },
      { svg: p4, cap: "The fix leaves <code>append</code> no room to share. The test now builds its base with spare capacity, so the bug can't come back." },
    ];
  }

  function sliceComic(el) {
    I.comic(el, comicPanels(), "An illustrative story, not a real incident.");
  }

  I.register("slice-window", sliceWindow);
  I.register("slice-append", sliceAppend);
  I.register("slice-alias", sliceAlias);
  I.register("slice-comic", sliceComic);
})();
