"use strict";
// Unit tests for the timer state machine. Run: node --test tests/js/
const test = require("node:test");
const assert = require("node:assert/strict");
const Core = require("../../docs/javascripts/pomodoro-core.js");

const MIN = 60 * 1000;
const cfg = Core.DEFAULT_CONFIG;
const T0 = 1_800_000_000_000; // a fixed "now" in epoch ms

test("defaults are 20-minute focus and 5-minute break", () => {
  assert.equal(cfg.focusMs, 20 * MIN);
  assert.equal(cfg.breakMs, 5 * MIN);
});

test("initial state is an idle 20:00 focus session", () => {
  const s = Core.initial(cfg);
  assert.equal(s.mode, "focus");
  assert.equal(s.status, "idle");
  assert.equal(Core.remaining(s, T0), 20 * MIN);
  assert.equal(Core.format(Core.remaining(s, T0)), "20:00");
  assert.equal(Core.primaryAction(s), "start");
});

test("start, then time passes", () => {
  const s = Core.start(Core.initial(cfg), T0);
  assert.equal(s.status, "running");
  assert.equal(s.endsAt, T0 + 20 * MIN);
  assert.equal(Core.format(Core.remaining(s, T0 + 1000)), "19:59");
  assert.equal(Core.format(Core.remaining(s, T0 + 1500)), "19:59");
  assert.equal(Core.primaryAction(s), "pause");
});

test("pause freezes the remaining time and resume continues from it", () => {
  const running = Core.start(Core.initial(cfg), T0);
  const paused = Core.pause(running, T0 + 5 * MIN);
  assert.equal(paused.status, "paused");
  assert.equal(paused.endsAt, null);
  assert.equal(Core.remaining(paused, T0 + 50 * MIN), 15 * MIN, "paused time must not move");
  assert.equal(Core.primaryAction(paused), "resume");

  const resumed = Core.start(paused, T0 + 60 * MIN);
  assert.equal(resumed.status, "running");
  assert.equal(resumed.endsAt, T0 + 60 * MIN + 15 * MIN);
});

test("reset returns to an idle 20:00 focus session from any state", () => {
  const running = Core.start(Core.initial(cfg), T0);
  for (const s of [running, Core.pause(running, T0 + MIN), Core.tick(running, T0 + 21 * MIN),
    Core.startBreak(running, T0, cfg)]) {
    const r = Core.reset(s, cfg);
    assert.deepEqual(r, Core.initial(cfg));
  }
});

test("tick before the end is a no-op; tick at the end finishes", () => {
  const s = Core.start(Core.initial(cfg), T0);
  assert.equal(Core.tick(s, T0 + 20 * MIN - 1), s, "same object when nothing changes");
  const done = Core.tick(s, T0 + 20 * MIN);
  assert.equal(done.status, "done");
  assert.equal(done.mode, "focus");
  assert.equal(Core.remaining(done, T0 + 30 * MIN), 0);
  assert.equal(Core.format(0), "00:00");
});

test("pausing after the end finishes instead of pausing at zero", () => {
  const s = Core.start(Core.initial(cfg), T0);
  assert.equal(Core.pause(s, T0 + 25 * MIN).status, "done");
});

test("focus -> break -> focus transitions", () => {
  const focusDone = Core.tick(Core.start(Core.initial(cfg), T0), T0 + 20 * MIN);
  assert.equal(Core.primaryAction(focusDone), "break");

  const t1 = T0 + 21 * MIN;
  const brk = Core.startBreak(focusDone, t1, cfg);
  assert.equal(brk.mode, "break");
  assert.equal(brk.status, "running");
  assert.equal(Core.format(Core.remaining(brk, t1)), "05:00");
  assert.equal(Core.primaryAction(brk), "pause");

  const breakDone = Core.tick(brk, t1 + 5 * MIN);
  assert.equal(breakDone.status, "done");
  assert.equal(breakDone.mode, "break");
  assert.equal(Core.primaryAction(breakDone), "focus");

  const t2 = t1 + 6 * MIN;
  const focus = Core.startFocus(breakDone, t2, cfg);
  assert.equal(focus.mode, "focus");
  assert.equal(focus.status, "running");
  assert.equal(focus.endsAt, t2 + 20 * MIN);
});

test("no-op transitions return the same state", () => {
  const idle = Core.initial(cfg);
  assert.equal(Core.pause(idle, T0), idle);
  const running = Core.start(idle, T0);
  assert.equal(Core.start(running, T0 + 1000), running);
  const done = Core.tick(running, T0 + 20 * MIN);
  assert.equal(Core.start(done, T0 + 21 * MIN), done);
  assert.equal(Core.pause(done, T0 + 21 * MIN), done);
});

test("serialize/deserialize round-trips a running session (simulated reload)", () => {
  const s = Core.start(Core.initial(cfg), T0);
  const restored = Core.deserialize(Core.serialize(s), cfg);
  assert.deepEqual(restored, s);
  assert.equal(Core.remaining(restored, T0 + 2 * MIN), Core.remaining(s, T0 + 2 * MIN));
});

test("a reload after the session ended restores as done", () => {
  const s = Core.start(Core.initial(cfg), T0);
  const restored = Core.deserialize(Core.serialize(s), cfg);
  assert.equal(Core.tick(restored, T0 + 3 * 60 * MIN).status, "done");
});

test("paused sessions survive a reload unchanged", () => {
  const paused = Core.pause(Core.start(Core.initial(cfg), T0), T0 + 7 * MIN);
  const restored = Core.deserialize(Core.serialize(paused), cfg);
  assert.deepEqual(restored, paused);
  assert.equal(Core.remaining(restored, T0 + 99 * MIN), 13 * MIN);
});

test("clock jumps never produce negative or inflated remaining time", () => {
  const s = Core.start(Core.initial(cfg), T0);
  // Clock jumps forward past the end.
  assert.equal(Core.remaining(s, T0 + 10 * 60 * MIN), 0);
  assert.equal(Core.tick(s, T0 + 10 * 60 * MIN).status, "done");
  // Clock jumps backward before the start: clamp to the session length.
  assert.equal(Core.remaining(s, T0 - 60 * MIN), 20 * MIN);
  assert.equal(Core.format(Core.remaining(s, T0 - 60 * MIN)), "20:00");
  assert.equal(Core.tick(s, T0 - 60 * MIN), s);
});

test("garbage or stale storage falls back to the initial state", () => {
  const init = Core.initial(cfg);
  const bad = [
    null,
    "",
    "not json",
    "42",
    JSON.stringify({ v: 999, mode: "focus", status: "running", endsAt: T0, remainingMs: 1, durationMs: 2 }),
    JSON.stringify({ v: 1, mode: "nap", status: "running", endsAt: T0, remainingMs: 1, durationMs: 2 }),
    JSON.stringify({ v: 1, mode: "focus", status: "sleeping", endsAt: T0, remainingMs: 1, durationMs: 2 }),
    JSON.stringify({ v: 1, mode: "focus", status: "running", endsAt: "soon", remainingMs: 1, durationMs: 2 }),
    JSON.stringify({ v: 1, mode: "focus", status: "paused", endsAt: null, remainingMs: -5, durationMs: 2 }),
    JSON.stringify({ v: 1, mode: "focus", status: "paused", endsAt: null, remainingMs: 5, durationMs: 2 }),
    JSON.stringify({ v: 1, mode: "focus", status: "paused", endsAt: null, remainingMs: 1, durationMs: 0 }),
  ];
  for (const raw of bad) {
    assert.deepEqual(Core.deserialize(raw, cfg), init, `input: ${raw}`);
  }
});

test("an idle state always adopts the current configuration", () => {
  const short = { focusMs: 10_000, breakMs: 5_000 };
  const raw = Core.serialize(Core.initial(cfg));
  assert.deepEqual(Core.deserialize(raw, short), Core.initial(short));
});

test("another tab's update is adopted as-is (cross-tab sync)", () => {
  // Tab A starts the timer and writes it to storage.
  const a = Core.start(Core.initial(cfg), T0);
  const written = Core.serialize(a);
  // Tab B receives the storage event and adopts it.
  const b = Core.deserialize(written, cfg);
  assert.equal(Core.remaining(b, T0 + 90_000), Core.remaining(a, T0 + 90_000));
  // Tab B pauses; tab A adopts B's write.
  const bPaused = Core.pause(b, T0 + 4 * MIN);
  const aAdopted = Core.deserialize(Core.serialize(bPaused), cfg);
  assert.equal(aAdopted.status, "paused");
  assert.equal(Core.remaining(aAdopted, T0 + 50 * MIN), 16 * MIN);
});

test("format rounds up to whole seconds", () => {
  assert.equal(Core.format(0), "00:00");
  assert.equal(Core.format(-500), "00:00");
  assert.equal(Core.format(1), "00:01");
  assert.equal(Core.format(1000), "00:01");
  assert.equal(Core.format(1001), "00:02");
  assert.equal(Core.format(59_999), "01:00");
  assert.equal(Core.format(20 * MIN), "20:00");
});

test("parseDuration reads the ?pomodoro= dev override", () => {
  assert.equal(Core.parseDuration("10s"), 10_000);
  assert.equal(Core.parseDuration("2m"), 2 * MIN);
  assert.equal(Core.parseDuration("0s"), null);
  assert.equal(Core.parseDuration("5h"), null);
  assert.equal(Core.parseDuration("abc"), null);
  assert.equal(Core.parseDuration(""), null);
  assert.equal(Core.parseDuration(null), null);
  assert.equal(Core.parseDuration("999m"), null, "capped at 120 minutes");
});

test("devConfig halves the focus length for the break, at least 3 seconds", () => {
  assert.deepEqual(Core.devConfig(10_000), { focusMs: 10_000, breakMs: 5_000 });
  assert.deepEqual(Core.devConfig(4_000), { focusMs: 4_000, breakMs: 3_000 });
});
