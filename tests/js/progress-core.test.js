"use strict";

// Course progress (docs/javascripts/progress-core.js): three sessions a day,
// and days numbered from 01 with no fixed end.
const test = require("node:test");
const assert = require("node:assert/strict");
const P = require("../../docs/javascripts/progress-core.js");

const N = P.SESSIONS;
const pad = (n) => (n < 10 ? "0" : "") + n;
const LAST = pad(P.LAST_DAY);

function allDone(state, day) {
  for (let n = 1; n <= N; n++) state = P.setDone(state, day, n, true);
  return state;
}

test("a day has three sessions", () => {
  assert.equal(N, 3);
});

test("parse survives junk and drops invalid entries", () => {
  assert.deepEqual(P.parse("not json"), P.empty());
  assert.deepEqual(P.parse("null"), P.empty());
  const s = P.parse(JSON.stringify({
    done: { "05": [2, 1, 2, 4, 1.5], "00": [1], [pad(P.LAST_DAY + 1)]: [1], x: [1] },
    last: { day: "05", session: 2, label: "S2", url: "/u", at: 5 },
  }));
  assert.deepEqual(s.done, { "05": [1, 2] });
  assert.equal(s.last.session, 2);
  assert.equal(P.parse(JSON.stringify({ last: { day: "05", session: N + 1 } })).last, null);
});

test("setDone toggles without mutating", () => {
  const a = P.empty();
  const c = P.setDone(P.setDone(a, "01", 2, true), "01", 1, true);
  assert.deepEqual(a.done, {});
  assert.deepEqual(c.done["01"], [1, 2]);
  assert.equal(P.count(c, "01"), 2);
  assert.ok(P.isDone(c, "01", 1));
  assert.deepEqual(P.setDone(P.setDone(c, "01", 1, false), "01", 2, false).done, {});
});

test("firstOpen finds the first unfinished session", () => {
  const s = P.setDone(P.empty(), "03", 1, true);
  assert.equal(P.firstOpen(s, "03"), 2);
  assert.equal(P.firstOpen(allDone(s, "03"), "03"), 0);
});

test("resume continues a day, or moves to the next one when it's done", () => {
  assert.equal(P.resume(P.empty()), null);
  const last = { day: "05", session: 2, label: "S2 · Build", url: "/course/day-05/#s2-build", at: 1 };
  let s = P.setLast(P.empty(), last);
  assert.deepEqual(P.resume(s), { kind: "continue", day: "05", session: 2, label: last.label, url: last.url });
  s = allDone(s, "05");
  assert.deepEqual(P.resume(s), { kind: "next-day", day: "06", session: 1 });
  const end = allDone(P.setLast(P.empty(), Object.assign({}, last, { day: LAST })), LAST);
  assert.deepEqual(P.resume(end), { kind: "finished", day: LAST });
});

test("sessionOf reads the three session headings", () => {
  assert.equal(P.sessionOf("S1 · Learn"), 1);
  assert.equal(P.sessionOf(" S2 · Build "), 2);
  assert.equal(P.sessionOf("S3 · Finish and explain"), 3);
  assert.equal(P.sessionOf("S4 · Nope"), null);
  assert.equal(P.sessionOf("Start"), null);
  assert.equal(P.sessionOf("Wrap-up"), null);
});
