/* Day 10 illustrations: two transactions lose an update, and two
 * transactions locking in opposite orders deadlock. */
(function () {
  "use strict";
  if (typeof window === "undefined") return;
  var I = window.Illo;

  // ---- lost-update ------------------------------------------------------------
  //
  // Two lanes, T1 and T2, with the account row between them. Each step adds
  // lines to the lanes; the row shows the committed balance.

  function lanes(t1, t2, row, o) {
    o = o || {};
    var out = [];
    out.push(I.box(30, 14, 250, 34, { tone: "blue", text: "T1: payout of 60", rx: 6, solid: true }));
    out.push(I.box(440, 14, 250, 34, { tone: "orange", text: "T2: payout of 60", rx: 6, solid: true }));
    function lane(x, items, tone) {
      items.forEach(function (it, i) {
        var y = 62 + i * 34;
        out.push(I.box(x, y, 250, 28, { tone: it.tone || tone, text: it.t, mono: true, rx: 5, dashed: it.wait }));
      });
    }
    lane(30, t1, "blue");
    lane(440, t2, "orange");
    out.push(I.box(300, 110, 120, 80, { tone: o.rowTone || "muted", text: "balance", sub: String(row), rx: 10, solid: true }));
    out.push(I.text(360, 92, "accounts row", "illo-small", "middle"));
    if (o.lock) out.push(I.text(360, 212, "row lock: " + o.lock, "illo-small illo-mono", "middle"));
    if (o.verdict) out.push(I.text(360, 250, o.verdict, "illo-small " + (o.ok ? "illo-text-green" : "illo-text-red"), "middle"));
    return I.svg(720, 264, o.label || "Two transactions", out.join(""), "illo__svg--scene");
  }

  function lostUpdate(el) {
    var sel1 = { t: "SELECT balance → 100" };
    var sel2 = { t: "SELECT balance → 100" };
    var steps = [
      { say: "READ COMMITTED, no lock. Both transactions read the balance: 100 each.",
        draw: function () { return lanes([sel1], [sel2], 100, { label: "Both read 100" }); } },
      { say: "Both check 60 ≤ 100 against what they read. T1 writes balance = 40 and holds the row lock; T2's identical UPDATE waits for that lock.",
        draw: function () { return lanes([sel1, { t: "UPDATE balance = 40" }], [sel2, { t: "UPDATE balance = 40", wait: true }], 100, { lock: "T1", label: "T1 writes, T2 waits" }); } },
      { say: "T1 commits. T2 resumes and writes the absolute value it computed from its stale read: 40 again. Then it commits.",
        draw: function () { return lanes([sel1, { t: "UPDATE balance = 40" }, { t: "COMMIT" }], [sel2, { t: "UPDATE balance = 40" }, { t: "COMMIT" }], 40, { lock: "T2", label: "Both commit" }); } },
      { say: "The balance says 40, but 120 left the account. Being in a transaction didn't help: each write was based on a read that was already stale.",
        draw: function () { return lanes([sel1, { t: "UPDATE balance = 40" }, { t: "COMMIT" }], [sel2, { t: "UPDATE balance = 40" }, { t: "COMMIT" }], 40, { rowTone: "red", verdict: "balance 40, but 120 paid out", label: "A lost update" }); } },
      { say: "Fix: SELECT … FOR UPDATE. T2's read waits for T1's commit, then sees 40, and refuses the payout. (A conditional UPDATE or SERIALIZABLE also works.)",
        draw: function () {
          return lanes([{ t: "SELECT … FOR UPDATE → 100" }, { t: "UPDATE balance = 40" }, { t: "COMMIT" }],
            [{ t: "SELECT … FOR UPDATE", wait: true }, { t: "… → 40 (after T1)" }, { t: "60 > 40: refuse", tone: "green" }], 40,
            { rowTone: "green", ok: true, verdict: "balance 40, 60 paid out", lock: "T1, then T2", label: "FOR UPDATE serializes the two" });
        } },
    ];
    I.stepper(el, { steps: steps });
  }

  // ---- lock-order ---------------------------------------------------------------

  function lockOrder(el) {
    var out = [];
    function scene(x, title, deadlock) {
      out.push(I.text(x + 150, 20, title, "illo-box__text", "middle"));
      out.push(I.box(x + 20, 50, 90, 50, { tone: "muted", text: "row a", mono: true, solid: true }));
      out.push(I.box(x + 190, 50, 90, 50, { tone: "muted", text: "row b", mono: true, solid: true }));
      out.push(I.mini(x + 65, 170, { tone: "blue", label: "T1" }));
      out.push(I.mini(x + 235, 170, { tone: "orange", label: "T2", mood: deadlock ? "wait" : "wait" }));
      if (deadlock) {
        out.push(I.arrow(x + 65, 158, x + 65, 104, "illo-tone-blue"));
        out.push(I.text(x + 10, 135, "holds", "illo-index"));
        out.push(I.arrow(x + 235, 158, x + 235, 104, "illo-tone-orange"));
        out.push(I.text(x + 244, 135, "holds", "illo-index"));
        out.push(I.arrow(x + 80, 160, x + 200, 104, "illo-tone-red", true));
        out.push(I.arrow(x + 220, 160, x + 100, 104, "illo-tone-red", true));
        out.push(I.text(x + 150, 240, "each waits for the other: deadlock", "illo-small illo-text-red", "middle"));
        out.push(I.text(x + 150, 258, "Postgres aborts one with 40P01", "illo-small", "middle"));
      } else {
        out.push(I.arrow(x + 65, 158, x + 65, 104, "illo-tone-blue"));
        out.push(I.arrow(x + 80, 158, x + 205, 104, "illo-tone-blue"));
        out.push(I.text(x + 10, 135, "holds a, b", "illo-index"));
        out.push(I.arrow(x + 225, 160, x + 105, 104, "illo-tone-orange", true));
        out.push(I.text(x + 150, 240, "T2 queues behind T1 for row a", "illo-small illo-text-green", "middle"));
        out.push(I.text(x + 150, 258, "ORDER BY id FOR UPDATE: one order for all", "illo-small", "middle"));
      }
    }
    scene(10, "T1 locks a then b, T2 locks b then a", true);
    scene(370, "Everyone locks in id order", false);
    I.figure(el, I.svg(720, 276, "Locking rows in opposite orders deadlocks; locking in one shared order queues instead.", out.join(""), "illo__svg--scene"),
      "Two transactions that lock the same rows in opposite orders can each hold what the other needs. Lock in one order that every transaction agrees on and they queue instead.");
  }

  I.register("lost-update", lostUpdate);
  I.register("lock-order", lockOrder);
})();
