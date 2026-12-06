"use strict";

// The pure model behind the append sandbox in docs/javascripts/illustrations.js.

const test = require("node:test");
const assert = require("node:assert/strict");
const Illo = require("../../docs/javascripts/illustrations/day02.js");

function run(startCap, n) {
  let s = Illo.newSandbox(startCap);
  const caps = [];
  for (let i = 0; i < n; i++) {
    s = Illo.appendOne(s);
    if (caps[caps.length - 1] !== s.cap) caps.push(s.cap);
  }
  return { s, caps };
}

test("a nil []int grows 4, 8, 16, 32 like the page's Go 1.26 output", () => {
  assert.deepEqual(run(0, 32).caps, [4, 8, 16, 32]);
});

test("append writes in place while there is room", () => {
  let s = Illo.appendOne(Illo.newSandbox(3));
  assert.deepEqual(s.event, { kind: "write", index: 0 });
  assert.equal(s.arrays, 1);
  assert.equal(s.copied, 0);
  assert.equal(s.old, null);
});

test("a full slice reallocates, copies every element and keeps the old array", () => {
  let s = Illo.newSandbox(3);
  for (let i = 0; i < 4; i++) s = Illo.appendOne(s);
  assert.equal(s.len, 4);
  assert.equal(s.cap, 6);
  assert.deepEqual(s.event, { kind: "grow", index: 3, from: 3, to: 6, moved: 3 });
  assert.deepEqual(s.old, { len: 3, cap: 3 });
  assert.equal(s.arrays, 2);
  assert.equal(s.copied, 3);
});

test("the first append to a nil slice allocates without copying", () => {
  const s = Illo.appendOne(Illo.newSandbox(0));
  assert.equal(s.event.kind, "grow");
  assert.equal(s.old, null);
  assert.equal(s.arrays, 1);
  assert.equal(s.copied, 0);
});

// ---- Day 1, 4, 5 and 9 models ----------------------------------------------

const D1 = require("../../docs/javascripts/illustrations/day01.js");
const D4 = require("../../docs/javascripts/illustrations/day04.js");
const D5 = require("../../docs/javascripts/illustrations/day05.js");
const D9 = require("../../docs/javascripts/illustrations/day09.js");

test("int8 wraps in two's complement like Go", () => {
  assert.equal(D1.wrap8(127 + 1), -128);
  assert.equal(D1.wrap8(-128 - 1), 127);
  assert.equal(D1.wrap8(300), 44);
  assert.equal(D1.bits8(-1).join(""), "11111111");
  assert.equal(D1.bits8(-128).join(""), "10000000");
  assert.equal(D1.bits8(5).join(""), "00000101");
});

test("the heap goal follows GOGC and is capped by GOMEMLIMIT", () => {
  assert.equal(D4.heapGoal(100, 0, 32), 64);
  assert.equal(D4.heapGoal(200, 0, 32), 96);
  assert.equal(D4.heapGoal(100, 48, 32), 48);
  assert.equal(D4.heapGoal("off", 0, 32), Infinity);
  assert.equal(D4.heapGoal("off", 80, 32), 80);
});

test("doubling GOGC roughly halves the number of cycles", () => {
  const a = D4.gcSim({ gogc: 100, limit: 0, live: 32, rate: 8, T: 60 });
  const b = D4.gcSim({ gogc: 200, limit: 0, live: 32, rate: 8, T: 60 });
  assert.equal(a.cycles, 15);
  assert.equal(b.cycles, 7);
  assert.equal(D4.gcSim({ gogc: 100, limit: 48, live: 44, rate: 8, T: 60 }).thrash, true);
});

test("an unbuffered send waits for a receiver, then hands off directly", () => {
  let c = D5.chanSend(D5.chanNew(0));
  assert.equal(c.event.kind, "send-blocked");
  c = D5.chanRecv(c);
  assert.equal(c.event.kind, "from-sender");
  assert.deepEqual(c.got, { r: 1, v: 1, ok: true });
  assert.equal(c.sendq.length, 0);
});

test("a buffered channel is FIFO and refills from waiting senders", () => {
  let c = D5.chanNew(1);
  c = D5.chanSend(c); // v1 buffered
  c = D5.chanSend(c); // v2 waits
  assert.deepEqual([c.buf, c.sendq], [[1], [2]]);
  c = D5.chanRecv(c);
  assert.equal(c.got.v, 1);
  assert.deepEqual([c.buf, c.sendq], [[2], []]);
});

test("close wakes receivers with ok=false and panics waiting senders", () => {
  let c = D5.chanRecv(D5.chanNew(0));
  c = D5.chanClose(c);
  assert.deepEqual(c.event.woke, [1]);
  c = D5.chanRecv(c);
  assert.deepEqual(c.got, { r: 2, v: 0, ok: false });
  assert.equal(D5.chanSend(c).event.kind, "panic");
  assert.equal(D5.chanClose(c).event.kind, "panic");
  let s = D5.chanSend(D5.chanNew(0));
  assert.deepEqual(D5.chanClose(s).event.panicked, [1]);
});

test("retries without jitter arrive together; full jitter spreads them", () => {
  const o = { base: 100, maxWait: 1000, attempts: 3, callMs: 20, seed: 7 };
  const exp = D9.retryTimes("exponential", 24, o);
  assert.deepEqual(exp[0], [0, 120, 340]);
  assert.equal(D9.peak(exp, 20).peak, 24);
  const jit = D9.retryTimes("jitter", 24, o);
  assert.ok(D9.peak(jit, 20).peak < 12);
  for (const ts of jit) {
    assert.ok(ts[1] >= 20 && ts[1] < 120);
    assert.ok(ts[2] - ts[1] >= 20 && ts[2] - ts[1] < 220);
  }
});
