/*
 * Header Pomodoro widget: 20-minute focus sessions with an optional 5-minute
 * break. State lives in localStorage so it survives instant navigation,
 * reloads and multiple tabs. All timing logic is in pomodoro-core.js.
 *
 * Dev/demo override: append ?pomodoro=10s (or =2m) to any page URL to run
 * short sessions under a separate storage key.
 */
(function () {
  "use strict";

  var Core = window.PomodoroCore;
  if (!Core || window.__pomodoroLoaded) return;
  window.__pomodoroLoaded = true;

  var params = new URLSearchParams(window.location.search);
  var devMs = Core.parseDuration(params.get("pomodoro"));
  var config = devMs ? Core.devConfig(devMs) : Core.DEFAULT_CONFIG;

  // GitHub Pages serves every project of a user from one origin, so the key
  // is namespaced to this course.
  var KEY = "go4cpp.pomodoro.v1" + (devMs ? ".dev" : "");
  var CHIME_KEY = KEY + ".chimed";

  var TITLE_BREAK = "\u23F0 Break time \u00B7 ";
  var TITLE_WORK = "\u23F0 Back to work \u00B7 ";
  var TITLE_PREFIX_RE = /^\u23F0 [^\u00B7]* \u00B7 /;

  // Material Design Icons (Apache 2.0): timer-outline, coffee, play, pause, replay.
  var ICONS = {
    focus:
      "M12 20a7 7 0 0 1-7-7 7 7 0 0 1 7-7 7 7 0 0 1 7 7 7 7 0 0 1-7 7m7.03-12.61 1.42-1.42c-.45-.51-.9-.97-1.41-1.41L17.62 6c-1.55-1.26-3.5-2-5.62-2a9 9 0 0 0-9 9 9 9 0 0 0 9 9c5 0 9-4.03 9-9 0-2.12-.74-4.07-1.97-5.61M11 14h2V8h-2m4-7H9v2h6z",
    break:
      "M2 21h18v-2H2M20 8h-2V5h2m0-2H4v10a4 4 0 0 0 4 4h6a4 4 0 0 0 4-4v-3h2a2 2 0 0 0 2-2V5a2 2 0 0 0-2-2",
    play: "M8 5.14v14l11-7z",
    pause: "M14 19h4V5h-4M6 19h4V5H6z",
    reset:
      "M12 5V1L7 6l5 5V7a6 6 0 0 1 6 6 6 6 0 0 1-6 6 6 6 0 0 1-6-6H4a8 8 0 0 0 8 8 8 8 0 0 0 8-8 8 8 0 0 0-8-8",
  };

  function length(ms) {
    return ms >= 60000 && ms % 60000 === 0 ? ms / 60000 + "-minute" : Math.round(ms / 1000) + "-second";
  }

  var ACTIONS = {
    start: { icon: "play", label: "Start a " + length(config.focusMs) + " focus session" },
    pause: { icon: "pause", label: "Pause the timer" },
    resume: { icon: "play", label: "Resume the timer" },
    break: { icon: "break", label: "Start a " + length(config.breakMs) + " break" },
    focus: { icon: "focus", label: "Start the next " + length(config.focusMs) + " focus session" },
  };

  var state = Core.initial(config);
  var refs = null;
  var alarmTimer = null;
  var displayTimer = null;
  var audioCtx = null;

  function now() {
    return Date.now();
  }

  // ---- persistence --------------------------------------------------------

  function load() {
    try {
      return Core.deserialize(window.localStorage.getItem(KEY), config);
    } catch (_e) {
      return state; // storage blocked: keep the in-memory state
    }
  }

  function save(s) {
    try {
      window.localStorage.setItem(KEY, Core.serialize(s));
    } catch (_e) {
      /* storage blocked or full: the timer still works in this tab */
    }
  }

  // ---- DOM ----------------------------------------------------------------

  function icon(name) {
    var ns = "http://www.w3.org/2000/svg";
    var svg = document.createElementNS(ns, "svg");
    svg.setAttribute("viewBox", "0 0 24 24");
    svg.setAttribute("aria-hidden", "true");
    svg.setAttribute("focusable", "false");
    var path = document.createElementNS(ns, "path");
    path.setAttribute("d", ICONS[name]);
    svg.appendChild(path);
    return svg;
  }

  function button(cls) {
    var b = document.createElement("button");
    b.type = "button";
    b.className = "pomodoro__btn " + cls;
    return b;
  }

  function build() {
    var root = document.createElement("div");
    root.id = "pomodoro";
    root.className = "pomodoro";
    root.setAttribute("role", "group");
    root.setAttribute("aria-label", "Pomodoro timer");

    var mode = document.createElement("span");
    mode.className = "pomodoro__mode";

    var time = document.createElement("span");
    time.className = "pomodoro__time";
    time.setAttribute("role", "timer");

    var primary = button("pomodoro__primary");
    primary.addEventListener("click", function () {
      act(primary.getAttribute("data-action"));
    });

    var reset = button("pomodoro__reset");
    reset.setAttribute("aria-label", "Reset the timer");
    reset.title = "Reset the timer";
    reset.appendChild(icon("reset"));
    reset.addEventListener("click", function () {
      act("reset");
    });

    var live = document.createElement("span");
    live.className = "pomodoro__sr";
    live.setAttribute("aria-live", "polite");
    live.setAttribute("aria-atomic", "true");

    root.appendChild(mode);
    root.appendChild(time);
    root.appendChild(primary);
    root.appendChild(reset);
    root.appendChild(live);
    return { root: root, mode: mode, time: time, primary: primary, reset: reset, live: live };
  }

  function mount() {
    var existing = document.getElementById("pomodoro");
    if (existing && refs && refs.root === existing) return;
    if (existing) existing.remove();

    refs = build();
    var inner = document.querySelector(".md-header__inner");
    if (inner) {
      var anchor =
        inner.querySelector(".md-header__option") ||
        inner.querySelector('label[for="__search"]') ||
        inner.querySelector(".md-search");
      if (anchor && anchor.parentNode === inner) inner.insertBefore(refs.root, anchor);
      else inner.appendChild(refs.root);
    } else {
      refs.root.classList.add("pomodoro--floating");
      document.body.appendChild(refs.root);
    }
  }

  function render() {
    if (!refs) return;
    var left = Core.remaining(state, now());
    var text = Core.format(left);
    if (refs.time.textContent !== text) refs.time.textContent = text;

    var modeName = state.mode === "focus" ? "Focus" : "Break";
    refs.time.setAttribute("aria-label", modeName + ", " + text + " left");
    refs.root.setAttribute("data-mode", state.mode);
    refs.root.setAttribute("data-status", state.status);

    if (refs.mode.getAttribute("data-mode") !== state.mode) {
      refs.mode.setAttribute("data-mode", state.mode);
      refs.mode.title = modeName;
      refs.mode.replaceChildren(icon(state.mode));
    }

    var action = Core.primaryAction(state);
    if (refs.primary.getAttribute("data-action") !== action) {
      var a = ACTIONS[action];
      refs.primary.setAttribute("data-action", action);
      refs.primary.setAttribute("aria-label", a.label);
      refs.primary.title = a.label;
      refs.primary.replaceChildren(icon(a.icon));
    }
    refs.reset.disabled = state.status === "idle";
  }

  function announce(message) {
    if (!refs || !message) return;
    var live = refs.live;
    live.textContent = "";
    window.setTimeout(function () {
      live.textContent = message;
    }, 60);
  }

  function updateTitle() {
    var base = document.title.replace(TITLE_PREFIX_RE, "");
    var prefix = "";
    if (state.status === "done") prefix = state.mode === "focus" ? TITLE_BREAK : TITLE_WORK;
    if (document.title !== prefix + base) document.title = prefix + base;
  }

  // ---- sound --------------------------------------------------------------

  // Browsers only allow audio after a user gesture, so the context is created
  // or resumed from clicks (Start, or any click while a session runs).
  function ensureAudio() {
    var AC = window.AudioContext || window.webkitAudioContext;
    if (!AC) return null;
    if (!audioCtx) {
      try {
        audioCtx = new AC();
      } catch (_e) {
        return null;
      }
    }
    if (audioCtx.state === "suspended" && audioCtx.resume) {
      var resumed = audioCtx.resume();
      if (resumed && resumed.catch) resumed.catch(function () {});
    }
    return audioCtx;
  }

  function chime() {
    var ctx = ensureAudio();
    if (!ctx) return;
    var t0 = ctx.currentTime + 0.05;
    [
      [784, 0],
      [1047, 0.32],
    ].forEach(function (note) {
      var osc = ctx.createOscillator();
      var gain = ctx.createGain();
      var at = t0 + note[1];
      osc.type = "sine";
      osc.frequency.value = note[0];
      gain.gain.setValueAtTime(0.0001, at);
      gain.gain.exponentialRampToValueAtTime(0.16, at + 0.02);
      gain.gain.exponentialRampToValueAtTime(0.0001, at + 0.6);
      osc.connect(gain);
      gain.connect(ctx.destination);
      osc.start(at);
      osc.stop(at + 0.62);
    });
  }

  // Several open tabs each schedule an alarm; only the first one to finish a
  // given session plays the chime.
  function chimeOnce(sessionId) {
    try {
      if (window.localStorage.getItem(CHIME_KEY) === sessionId) return;
      window.localStorage.setItem(CHIME_KEY, sessionId);
    } catch (_e) {
      /* fall through and chime */
    }
    chime();
  }

  // ---- timers -------------------------------------------------------------

  function schedule() {
    window.clearTimeout(alarmTimer);
    window.clearTimeout(displayTimer);
    alarmTimer = null;
    displayTimer = null;
    if (state.status !== "running") return;

    // One alarm per session, set from the absolute end time.
    alarmTimer = window.setTimeout(onAlarm, Math.max(0, state.endsAt - now()) + 30);
    scheduleDisplay();
  }

  // Display refresh aligned to whole seconds. Background tabs may throttle
  // this; it only redraws, and visibilitychange redraws on return.
  function scheduleDisplay() {
    var left = Core.remaining(state, now());
    var delay = left % 1000 || 1000;
    displayTimer = window.setTimeout(function () {
      render();
      if (state.status === "running") scheduleDisplay();
    }, delay + 15);
  }

  // Re-read shared state, then finish the session if its time is up.
  function onAlarm() {
    alarmTimer = null;
    var stored = load();
    var next = Core.tick(stored, now());
    if (next !== stored) {
      state = next;
      save(state);
      chimeOnce(String(stored.endsAt));
      // progress.js offers to mark the current session done.
      document.dispatchEvent(new CustomEvent("pomodoro:end", { detail: { mode: stored.mode } }));
      announce(
        stored.mode === "focus"
          ? "Focus session done. Time for a " + length(config.breakMs) + " break."
          : "Break over. Ready for the next focus session."
      );
    } else {
      state = stored;
    }
    schedule();
    render();
    updateTitle();
  }

  function act(action) {
    ensureAudio();
    var t = now();
    var current = Core.tick(load(), t);
    var next = current;
    var message = "";
    switch (action) {
      case "start":
        next = Core.start(current, t);
        message = "Focus session started.";
        break;
      case "resume":
        next = Core.start(current, t);
        message = "Timer resumed.";
        break;
      case "pause":
        next = Core.pause(current, t);
        message = "Timer paused with " + Core.format(Core.remaining(next, t)) + " left.";
        break;
      case "break":
        next = Core.startBreak(current, t, config);
        message = "Break started.";
        break;
      case "focus":
        next = Core.startFocus(current, t, config);
        message = "Focus session started.";
        break;
      case "reset":
        next = Core.reset(current, config);
        message = "Timer reset.";
        break;
      default:
        return;
    }
    state = next;
    save(state);
    schedule();
    render();
    updateTitle();
    announce(message);
  }

  // ---- wiring -------------------------------------------------------------

  function refresh() {
    mount();
    render();
    updateTitle();
  }

  function init() {
    // A session that ended while the page was closed is shown as done,
    // without a chime.
    var stored = load();
    state = Core.tick(stored, now());
    if (state !== stored) save(state);
    refresh();
    schedule();

    window.addEventListener("storage", function (e) {
      if (e.key !== KEY) return;
      var prev = state;
      state = Core.deserialize(e.newValue, config);
      schedule();
      render();
      updateTitle();
      // Another tab finished the session: announce it here too (no chime).
      if (prev.status === "running" && state.status === "done") {
        announce(state.mode === "focus" ? "Focus session done. Time for a break." : "Break over.");
      }
    });

    document.addEventListener("visibilitychange", function () {
      if (!document.hidden) onAlarm();
    });

    // After a reload, the first click anywhere re-enables sound for the
    // running session.
    document.addEventListener(
      "pointerdown",
      function () {
        if (state.status === "running") ensureAudio();
      },
      true
    );

    // Instant navigation rewrites document.title; keep the prefix while done.
    if (window.MutationObserver && document.head) {
      new MutationObserver(updateTitle).observe(document.head, {
        childList: true,
        subtree: true,
        characterData: true,
      });
    }

    if (window.document$ && typeof window.document$.subscribe === "function") {
      window.document$.subscribe(refresh);
    }
  }

  if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", init);
  } else {
    init();
  }
})();
