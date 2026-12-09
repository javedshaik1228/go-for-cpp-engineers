/*
 * Course progress, pure part: which sessions you've marked done and where
 * you were last. progress.js stores it in localStorage and draws it;
 * tests/js/progress-core.test.js tests it in Node.
 *
 * state = {
 *   done: { "05": [1, 2] },   // sessions marked done, per day
 *   last: { day: "05", session: 3, label: "S3 · A race-free ledger",
 *           url: "/course/day-05/#s3-s5-build", at: 1765000000000 } | null
 * }
 */
(function (root, factory) {
  var api = factory();
  if (typeof module === "object" && module.exports) module.exports = api;
  else root.ProgressCore = api;
})(typeof self !== "undefined" ? self : this, function () {
  "use strict";

  // One-hour days: three 20-minute sessions. The course has no fixed end;
  // LAST_DAY is only the last day written so far.
  var SESSIONS = 3;
  var LAST_DAY = 43;

  function empty() {
    return { done: {}, last: null };
  }

  function validDay(day) {
    return /^\d\d$/.test(day) && +day >= 1 && +day <= LAST_DAY;
  }

  function parse(text) {
    try {
      var s = JSON.parse(text);
      if (!s || typeof s !== "object") return empty();
      var out = empty();
      if (s.done && typeof s.done === "object") {
        Object.keys(s.done).forEach(function (day) {
          if (!validDay(day) || !Array.isArray(s.done[day])) return;
          var list = s.done[day].filter(function (n) { return n >= 1 && n <= SESSIONS && n % 1 === 0; });
          if (list.length) out.done[day] = unique(list);
        });
      }
      if (s.last && validDay(s.last.day) && s.last.session >= 1 && s.last.session <= SESSIONS) {
        out.last = { day: s.last.day, session: s.last.session, label: String(s.last.label || ""), url: String(s.last.url || ""), at: +s.last.at || 0 };
      }
      return out;
    } catch (_e) {
      return empty();
    }
  }

  function unique(list) {
    return list.filter(function (n, i) { return list.indexOf(n) === i; }).sort(function (a, b) { return a - b; });
  }

  function isDone(state, day, n) {
    return (state.done[day] || []).indexOf(n) >= 0;
  }

  function count(state, day) {
    return (state.done[day] || []).length;
  }

  // setDone returns a new state with session n of day marked done or not.
  function setDone(state, day, n, on) {
    var list = (state.done[day] || []).filter(function (x) { return x !== n; });
    if (on) list.push(n);
    var done = Object.assign({}, state.done);
    if (list.length) done[day] = unique(list);
    else delete done[day];
    return { done: done, last: state.last };
  }

  function setLast(state, last) {
    return { done: state.done, last: last };
  }

  // firstOpen is the first session of day not yet done, or 0 if all are.
  function firstOpen(state, day) {
    for (var n = 1; n <= SESSIONS; n++) if (!isDone(state, day, n)) return n;
    return 0;
  }

  // resume says what to offer on the home page: carry on with the last
  // session, or, when that day is finished, start the next one.
  function resume(state) {
    var last = state.last;
    if (!last) return null;
    if (count(state, last.day) < SESSIONS) {
      return { kind: "continue", day: last.day, session: last.session, label: last.label, url: last.url };
    }
    var next = +last.day + 1;
    if (next > LAST_DAY) return { kind: "finished", day: last.day };
    var nd = (next < 10 ? "0" : "") + next;
    return { kind: "next-day", day: nd, session: 1 };
  }

  // sessionOf maps a heading's text to its session: "S2 · Build" is 2;
  // anything else, including a number past SESSIONS, is null.
  function sessionOf(text) {
    var m = /^S([1-9])\s*[·:]/.exec(String(text).trim());
    var n = m ? +m[1] : 0;
    return n >= 1 && n <= SESSIONS ? n : null;
  }

  return {
    SESSIONS: SESSIONS,
    LAST_DAY: LAST_DAY,
    empty: empty,
    parse: parse,
    isDone: isDone,
    count: count,
    setDone: setDone,
    setLast: setLast,
    firstOpen: firstOpen,
    resume: resume,
    sessionOf: sessionOf,
  };
});
