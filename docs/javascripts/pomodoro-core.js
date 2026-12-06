/*
 * Pomodoro timer state machine. Pure functions, no DOM, no clocks: every
 * function that needs the time takes `now` (epoch ms) as an argument, so the
 * same code runs in the browser and under `node --test`.
 *
 * State: { mode, status, endsAt, remainingMs, durationMs }
 *   mode        "focus" | "break"
 *   status      "idle" | "running" | "paused" | "done"
 *   endsAt      epoch ms when running, otherwise null
 *   remainingMs time left when idle/paused (0 when done)
 *   durationMs  full length of the current session, used to clamp clock jumps
 *
 * Remaining time while running is always derived from the absolute `endsAt`,
 * so throttled background timers or a reload can't make it drift.
 */
(function (root, factory) {
  if (typeof module === "object" && module.exports) {
    module.exports = factory();
  } else {
    root.PomodoroCore = factory();
  }
})(typeof self !== "undefined" ? self : this, function () {
  "use strict";

  var VERSION = 1;
  var SECOND = 1000;
  var MINUTE = 60 * SECOND;
  var MAX_SESSION_MS = 120 * MINUTE;
  var MODES = { focus: true, break: true };
  var STATUSES = { idle: true, running: true, paused: true, done: true };

  var DEFAULT_CONFIG = Object.freeze({ focusMs: 20 * MINUTE, breakMs: 5 * MINUTE });

  function assign(s, patch) {
    var out = {
      mode: s.mode,
      status: s.status,
      endsAt: s.endsAt,
      remainingMs: s.remainingMs,
      durationMs: s.durationMs,
    };
    for (var k in patch) {
      if (Object.prototype.hasOwnProperty.call(patch, k)) out[k] = patch[k];
    }
    return out;
  }

  function clamp(n, lo, hi) {
    return n < lo ? lo : n > hi ? hi : n;
  }

  function session(mode, durationMs, now) {
    return {
      mode: mode,
      status: "running",
      endsAt: now + durationMs,
      remainingMs: durationMs,
      durationMs: durationMs,
    };
  }

  function initial(config) {
    return {
      mode: "focus",
      status: "idle",
      endsAt: null,
      remainingMs: config.focusMs,
      durationMs: config.focusMs,
    };
  }

  function remaining(s, now) {
    if (s.status !== "running") return s.remainingMs;
    return clamp(s.endsAt - now, 0, s.durationMs);
  }

  function finish(s) {
    return assign(s, { status: "done", endsAt: null, remainingMs: 0 });
  }

  // idle or paused -> running. Anything else is a no-op.
  function start(s, now) {
    if (s.status !== "idle" && s.status !== "paused") return s;
    if (s.remainingMs <= 0) return finish(s);
    return assign(s, { status: "running", endsAt: now + s.remainingMs });
  }

  // running -> paused (or done, if the end already passed).
  function pause(s, now) {
    if (s.status !== "running") return s;
    var left = remaining(s, now);
    if (left <= 0) return finish(s);
    return assign(s, { status: "paused", endsAt: null, remainingMs: left });
  }

  // Returns the same object when nothing changes, so callers can compare.
  function tick(s, now) {
    if (s.status === "running" && remaining(s, now) <= 0) return finish(s);
    return s;
  }

  function reset(_s, config) {
    return initial(config);
  }

  function startBreak(_s, now, config) {
    return session("break", config.breakMs, now);
  }

  function startFocus(_s, now, config) {
    return session("focus", config.focusMs, now);
  }

  // What the main button does next.
  function primaryAction(s) {
    switch (s.status) {
      case "idle":
        return "start";
      case "running":
        return "pause";
      case "paused":
        return "resume";
      default:
        return s.mode === "focus" ? "break" : "focus";
    }
  }

  function serialize(s) {
    return JSON.stringify({
      v: VERSION,
      mode: s.mode,
      status: s.status,
      endsAt: s.endsAt,
      remainingMs: s.remainingMs,
      durationMs: s.durationMs,
    });
  }

  function isFiniteNumber(n) {
    return typeof n === "number" && isFinite(n);
  }

  // Never throws: anything unexpected becomes a fresh idle session.
  function deserialize(raw, config) {
    var fresh = initial(config);
    if (typeof raw !== "string" || raw === "") return fresh;
    var o;
    try {
      o = JSON.parse(raw);
    } catch (_e) {
      return fresh;
    }
    if (!o || typeof o !== "object" || o.v !== VERSION) return fresh;
    if (!MODES[o.mode] || !STATUSES[o.status]) return fresh;
    if (!isFiniteNumber(o.durationMs) || o.durationMs <= 0 || o.durationMs > MAX_SESSION_MS) return fresh;
    if (!isFiniteNumber(o.remainingMs) || o.remainingMs < 0 || o.remainingMs > o.durationMs) return fresh;
    if (o.status === "running" && !isFiniteNumber(o.endsAt)) return fresh;
    if (o.status === "idle") return fresh; // idle carries nothing worth keeping
    return {
      mode: o.mode,
      status: o.status,
      endsAt: o.status === "running" ? o.endsAt : null,
      remainingMs: o.status === "done" ? 0 : o.remainingMs,
      durationMs: o.durationMs,
    };
  }

  function pad(n) {
    return n < 10 ? "0" + n : String(n);
  }

  // "MM:SS", rounded up so a fresh 20-minute session reads 20:00.
  function format(ms) {
    var total = Math.max(0, Math.ceil(ms / SECOND));
    return pad(Math.floor(total / 60)) + ":" + pad(total % 60);
  }

  // Parses the ?pomodoro=10s / ?pomodoro=2m dev override. Returns ms or null.
  function parseDuration(text) {
    if (typeof text !== "string") return null;
    var m = /^(\d{1,4})(s|m)$/.exec(text.trim());
    if (!m) return null;
    var ms = parseInt(m[1], 10) * (m[2] === "m" ? MINUTE : SECOND);
    return ms >= SECOND && ms <= MAX_SESSION_MS ? ms : null;
  }

  function devConfig(focusMs) {
    return { focusMs: focusMs, breakMs: Math.max(3 * SECOND, Math.round(focusMs / 2)) };
  }

  return {
    DEFAULT_CONFIG: DEFAULT_CONFIG,
    initial: initial,
    remaining: remaining,
    start: start,
    pause: pause,
    tick: tick,
    reset: reset,
    startBreak: startBreak,
    startFocus: startFocus,
    primaryAction: primaryAction,
    serialize: serialize,
    deserialize: deserialize,
    format: format,
    parseDuration: parseDuration,
    devConfig: devConfig,
  };
});
