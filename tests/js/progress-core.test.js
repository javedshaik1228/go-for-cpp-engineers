"use strict";

// Course progress (docs/javascripts/progress-core.js).
const test = require("node:test");
const assert = require("node:assert/strict");
const P = require("../../docs/javascripts/progress-core.js");

test("parse survives junk and drops invalid entries", () => {
  assert.deepEqual(P.parse("not json"), P.empty());
  assert.deepEqual(P.parse("null"), P.empty());
  const s = P.parse(JSON.stringify({
    done: { "05": [2, 1, 2, 9, 1.5], "00": [1], "15": [1], x: [1] },
    last: { day: "05", session: 3, label: "S3", url: "/u", at: 5 },
  }));
  assert.deepEqual(s.done, { "05": [1, 2] });
  assert.equal(s.last.session, 3);
  assert.equal(P.parse(JSON.stringify({ last: { day: "05", session: 7 } })).last, null);
});

test("setDone toggles without mutating", () => {
  const a = P.empty();
  const b = P.setDone(a, "01", 2, true);
  const c = P.setDone(b, "01", 1, true);
  assert.deepEqual(a.done, {});
  assert.deepEqual(c.done["01"], [1, 2]);
  assert.equal(P.count(c, "01"), 2);
  assert.ok(P.isDone(c, "01", 1));
  const d = P.setDone(P.setDone(c, "01", 1, false), "01", 2, false);
  assert.deepEqual(d.done, {});
});

test("firstOpen finds the first unfinished session", () => {
  let s = P.setDone(P.setDone(P.empty(), "03", 1, true), "03", 2, true);
  assert.equal(P.firstOpen(s, "03"), 3);
  for (let n = 1; n <= 6; n++) s = P.setDone(s, "03", n, true);
  assert.equal(P.firstOpen(s, "03"), 0);
});

test("resume continues a day, or moves to the next one when it's done", () => {
  assert.equal(P.resume(P.empty()), null);
  const last = { day: "05", session: 3, label: "S3 · Fan-out", url: "/course/day-05/#s3-s5-build", at: 1 };
  let s = P.setLast(P.empty(), last);
  assert.deepEqual(P.resume(s), { kind: "continue", day: "05", session: 3, label: "S3 · Fan-out", url: last.url });
  for (let n = 1; n <= 6; n++) s = P.setDone(s, "05", n, true);
  assert.deepEqual(P.resume(s), { kind: "next-day", day: "06", session: 1 });
  let end = P.setLast(P.empty(), Object.assign({}, last, { day: "14" }));
  for (let n = 1; n <= 6; n++) end = P.setDone(end, "14", n, true);
  assert.deepEqual(P.resume(end), { kind: "finished", day: "14" });
});

test("sessionOf reads session headings", () => {
  assert.equal(P.sessionOf("S1 · Concepts"), 1);
  assert.equal(P.sessionOf(" S6 · Drill "), 6);
  assert.equal(P.sessionOf("S3–S5 · Build"), 3);
  assert.equal(P.sessionOf("S4 · Amounts"), 4);
  assert.equal(P.sessionOf("Start"), null);
  assert.equal(P.sessionOf("Wrap-up"), null);
  assert.equal(P.sessionOf("S7 · Nope"), null);
});
