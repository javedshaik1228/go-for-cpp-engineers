/*
 * Course progress on the page, so you never have to remember where you were:
 *
 * - Day pages get a strip under the title (S1 to S6, filled when done, the
 *   current one outlined), a "Mark done" button at the end of each session,
 *   and an optional focus mode that shows one session at a time.
 * - The home page and the course overview get a "pick up where you left
 *   off" card; the sidebar, the home day map and the overview table show
 *   how many sessions of each day are done.
 * - When a Pomodoro focus block ends on a day page, a small prompt offers to
 *   mark the current session done.
 *
 * Everything stays in this browser (localStorage). The model is in
 * progress-core.js.
 */
(function () {
  "use strict";

  var Core = window.ProgressCore;
  if (!Core || window.__progressLoaded) return;
  window.__progressLoaded = true;

  // v2: one-hour days, renumbered. Progress saved against the old 14 days
  // can't be mapped onto the new days, so it's cleared once and the home
  // page says so.
  var KEY = "gocourse.progress.v2";
  var OLD_KEY = "gocourse.progress.v1";
  var RESET_KEY = "gocourse.progress.reset";
  var FOCUS_KEY = "gocourse.focus.v1";
  var page = null; // the current day page, when on one

  try {
    if (window.localStorage.getItem(OLD_KEY) !== null) {
      window.localStorage.removeItem(OLD_KEY);
      window.localStorage.setItem(RESET_KEY, "1");
    }
  } catch (_e) { /* private mode */ }

  function load() {
    try { return Core.parse(window.localStorage.getItem(KEY)); } catch (_e) { return Core.empty(); }
  }
  function save(s) {
    try { window.localStorage.setItem(KEY, JSON.stringify(s)); } catch (_e) { /* private mode */ }
  }
  function focusOn() {
    try { return window.localStorage.getItem(FOCUS_KEY) === "1"; } catch (_e) { return false; }
  }
  function setFocusPref(on) {
    try { window.localStorage.setItem(FOCUS_KEY, on ? "1" : "0"); } catch (_e) { /* ignore */ }
  }

  function el(tag, cls, text) {
    var e = document.createElement(tag);
    if (cls) e.className = cls;
    if (text != null) e.textContent = text;
    return e;
  }
  function button(cls, text) {
    var b = el("button", cls, text);
    b.type = "button";
    return b;
  }
  function headingText(h) {
    var c = h.cloneNode(true);
    c.querySelectorAll(".headerlink").forEach(function (a) { a.remove(); });
    return c.textContent.trim();
  }
  function dayOf(href) {
    var m = /course\/day-(\d\d)(?:\/|\.html|$)/.exec(href || "");
    return m && m[1] !== "00" ? m[1] : null;
  }

  // ---- Day pages ---------------------------------------------------------------

  // Splits the article into sessions. 0 is the intro, 1-6 the sessions, 7
  // the wrap-up. The title, pagers and the strip stay visible always.
  var ALWAYS = "h1, nav.pager, .workspace-link, .session-strip, .md-content__button, .session-end";

  function readSessions(article) {
    var sessions = {}, current = 0;
    Array.prototype.forEach.call(article.children, function (child) {
      if (/^H[23]$/.test(child.tagName)) {
        var text = headingText(child);
        var n = Core.sessionOf(text);
        if (n) {
          current = n;
          if (!sessions[n]) sessions[n] = { n: n, start: child, label: text.replace(/^S3\s*[–-]\s*S5/, "S3"), els: [] };
          else if (/^S\d\s*·/.test(text)) sessions[n].label = text;
        } else if (child.tagName === "H2" && /^wrap-up$/i.test(text)) {
          current = 7;
        }
      }
      if (child.matches(ALWAYS)) return;
      child.dataset.session = current;
      if (sessions[current]) sessions[current].els.push(child);
    });
    for (var n = 1; n <= Core.SESSIONS; n++) if (!sessions[n]) return null;
    return sessions;
  }

  function labelOf(n) {
    return page.sessions[n].label;
  }

  function urlOf(n) {
    var start = page.sessions[n].start;
    return location.pathname + (start.id ? "#" + start.id : "");
  }

  function remember(n) {
    if (!page) return;
    page.current = n;
    var s = load();
    save(Core.setLast(s, { day: page.day, session: n, label: labelOf(n), url: urlOf(n), at: Date.now() }));
  }

  function drawStrip() {
    var s = load();
    page.dots.forEach(function (dot, i) {
      var n = i + 1, done = Core.isDone(s, page.day, n);
      dot.classList.toggle("is-done", done);
      dot.classList.toggle("is-current", n === page.current);
      dot.setAttribute("aria-label", labelOf(n) + (done ? ", done" : ""));
      if (n === page.current) dot.setAttribute("aria-current", "step");
      else dot.removeAttribute("aria-current");
    });
    var c = Core.count(s, page.day);
    page.countEl.textContent = c === Core.SESSIONS ? "Day done" : c + " of " + Core.SESSIONS + " done";
    page.ends.forEach(function (end) {
      var n = +end.dataset.for, done = Core.isDone(s, page.day, n);
      end.__done.setAttribute("aria-pressed", String(done));
      end.__done.textContent = done ? labelOf(n).split(" ·")[0] + " done" : "Mark " + labelOf(n).split(" ·")[0] + " done";
    });
    markLinks();
  }

  function setDone(n, on) {
    save(Core.setDone(load(), page.day, n, on));
    drawStrip();
  }

  function applyFocus() {
    var on = page.focus;
    document.documentElement.classList.toggle("focus-mode", on);
    page.focusBtn.setAttribute("aria-pressed", String(on));
    var show = page.current;
    page.article.querySelectorAll("[data-session]").forEach(function (e) {
      var n = +e.dataset.session;
      var visible = !on || n === show || (n === 0 && show === 1) || (n === 7 && show === Core.SESSIONS);
      e.classList.toggle("session-hidden", !visible);
    });
    page.ends.forEach(function (end) {
      end.classList.toggle("session-hidden", on && +end.dataset.for !== show);
    });
  }

  function goTo(n, scroll) {
    remember(n);
    applyFocus();
    drawStrip();
    if (scroll) {
      var target = page.focus && n === 1 ? page.article.querySelector("h1") : page.sessions[n].start;
      target.scrollIntoView({ block: "start" });
    }
  }

  // The session whose heading was passed last while scrolling.
  function sessionInView() {
    var line = window.innerHeight * 0.3, found = 1;
    for (var n = 1; n <= Core.SESSIONS; n++) {
      if (page.sessions[n].start.getBoundingClientRect().top < line) found = n;
    }
    return found;
  }

  var scrollTimer = null;
  function onScroll() {
    if (!page || page.focus) return;
    window.clearTimeout(scrollTimer);
    scrollTimer = window.setTimeout(function () {
      if (!page) return;
      var n = sessionInView();
      if (n !== page.current) { remember(n); drawStrip(); }
    }, 250);
  }

  // In focus mode, a link to something in another session switches to it.
  function sessionOfTarget(hash) {
    if (!page || !hash || hash.length < 2) return 0;
    var target;
    try { target = document.getElementById(decodeURIComponent(hash.slice(1))); } catch (_e) { return 0; }
    var holder = target && target.closest("[data-session]");
    var n = holder ? +holder.dataset.session : 0;
    return n === 0 ? 1 : n === 7 ? Core.SESSIONS : n;
  }

  function buildDay(article, day) {
    var sessions = readSessions(article);
    if (!sessions) return;
    var s = load();
    page = { day: day, article: article, sessions: sessions, dots: [], ends: [], focus: focusOn() };
    var fromHash = sessionOfTarget(location.hash);
    page.current = fromHash || (s.last && s.last.day === day ? s.last.session : Core.firstOpen(s, day) || 1);

    // The strip under the title.
    var strip = el("div", "session-strip");
    strip.setAttribute("role", "group");
    strip.setAttribute("aria-label", "Today's sessions");
    var dots = el("div", "session-strip__dots");
    for (var n = 1; n <= Core.SESSIONS; n++) {
      (function (n) {
        var dot = button("session-dot", "S" + n);
        dot.title = labelOf(n);
        dot.addEventListener("click", function () { goTo(n, true); });
        dots.append(dot);
        page.dots.push(dot);
      })(n);
    }
    page.countEl = el("span", "session-strip__count");
    page.focusBtn = button("session-strip__focus", "Focus mode");
    page.focusBtn.addEventListener("click", function () {
      page.focus = !page.focus;
      setFocusPref(page.focus);
      goTo(page.current, true);
    });
    strip.append(dots, page.countEl, page.focusBtn);
    var anchor = article.querySelector(".workspace-link") || article.querySelector("nav.pager--top") || article.querySelector("h1");
    anchor.after(strip);

    // "Mark done" (and, in focus mode, "Next") at the end of each session.
    for (var k = 1; k <= Core.SESSIONS; k++) {
      (function (n) {
        var end = el("div", "session-end");
        end.dataset.for = n;
        var done = button("session-end__done", "");
        done.addEventListener("click", function () {
          var on = done.getAttribute("aria-pressed") !== "true";
          setDone(n, on);
          if (on && page.focus && n < Core.SESSIONS) goTo(n + 1, true);
        });
        end.__done = done;
        end.append(done);
        if (n < Core.SESSIONS) {
          var next = button("session-end__next", "Next: " + labelOf(n + 1));
          next.addEventListener("click", function () { goTo(n + 1, true); });
          end.append(next);
        }
        var els = sessions[n].els;
        (els[els.length - 1] || sessions[n].start).after(end);
        page.ends.push(end);
      })(k);
    }

    applyFocus();
    drawStrip();
    if (fromHash || !page.focus) remember(page.current);
  }

  document.addEventListener("click", function (ev) {
    if (!page || !page.focus) return;
    var a = ev.target.closest && ev.target.closest("a[href*='#']");
    if (!a || a.pathname !== location.pathname) return;
    var n = sessionOfTarget(a.hash);
    if (n && n !== page.current) { remember(n); applyFocus(); drawStrip(); }
  }, true);
  window.addEventListener("hashchange", function () {
    var n = sessionOfTarget(location.hash);
    if (page && page.focus && n && n !== page.current) {
      goTo(n, false);
      var t = document.getElementById(decodeURIComponent(location.hash.slice(1)));
      if (t) t.scrollIntoView();
    }
  });
  window.addEventListener("scroll", onScroll, { passive: true });

  // ---- After a focus block -------------------------------------------------------

  var prompt = null;
  document.addEventListener("pomodoro:end", function (ev) {
    if (!page || !ev.detail || ev.detail.mode !== "focus") return;
    var n = page.current;
    if (Core.isDone(load(), page.day, n)) return;
    if (prompt) prompt.remove();
    prompt = el("div", "session-prompt");
    prompt.setAttribute("role", "status");
    prompt.append(el("p", "session-prompt__text", "Focus block done. Did you finish " + labelOf(n) + "?"));
    var yes = button("session-prompt__yes", "Mark " + labelOf(n).split(" ·")[0] + " done");
    var no = button("session-prompt__no", "Not yet");
    yes.addEventListener("click", function () { setDone(n, true); prompt.remove(); prompt = null; });
    no.addEventListener("click", function () { prompt.remove(); prompt = null; });
    var row = el("div", "session-prompt__row");
    row.append(yes, no);
    prompt.append(row);
    document.body.append(prompt);
  });

  // ---- Progress on links, and the "pick up" card ---------------------------------------

  function markLinks() {
    var s = load();
    var links = document.querySelectorAll(".md-nav a.md-nav__link, .day-map a, .md-typeset table td:first-child a");
    Array.prototype.forEach.call(links, function (a) {
      var day = dayOf(a.getAttribute("href"));
      if (!day || a.hash) return;
      var c = Core.count(s, day);
      if (c) a.dataset.progress = c === Core.SESSIONS ? "done" : c + "/" + Core.SESSIONS;
      else delete a.dataset.progress;
    });
  }

  function dayLink(day) {
    var links = document.querySelectorAll(".md-nav a.md-nav__link");
    for (var i = 0; i < links.length; i++) {
      if (dayOf(links[i].getAttribute("href")) === day && !links[i].hash) return links[i];
    }
    return null;
  }

  // Shown once, on the first home or overview page after the reset.
  function resetNotice(article) {
    try {
      if (window.localStorage.getItem(RESET_KEY) !== "1") return;
      window.localStorage.removeItem(RESET_KEY);
    } catch (_e) { return; }
    var note = el("div", "resume-card");
    var text = el("div", "resume-card__text");
    text.append(el("div", "resume-card__label", "The course changed"),
      el("div", "resume-card__what", "Days are now one hour each, so they were renumbered"),
      el("div", "resume-card__meta", "Your saved progress was cleared. Day 1 starts where the old Day 1 did."));
    note.append(text);
    var anchor = article.querySelector("nav.pager--top") || article.querySelector("h1");
    if (anchor) anchor.after(note);
  }

  function buildCard(article) {
    resetNotice(article);
    var r = Core.resume(load());
    if (!r || r.kind === "finished") return;
    var link = dayLink(r.day);
    if (!link) return;
    var title = link.textContent.trim();
    var card = el("div", "resume-card");
    var text = el("div", "resume-card__text");
    var go = el("a", "resume-card__go md-button md-button--primary");
    if (r.kind === "continue") {
      text.append(el("div", "resume-card__label", "Pick up where you left off"), el("div", "resume-card__what", title + ": " + r.label));
      var c = Core.count(load(), r.day);
      text.append(el("div", "resume-card__meta", c + " of " + Core.SESSIONS + " sessions done"));
      go.href = r.url || link.href;
      go.textContent = "Continue";
    } else {
      text.append(el("div", "resume-card__label", "Day " + +(r.day - 1) + " done"), el("div", "resume-card__what", "Next: " + title));
      go.href = link.href;
      go.textContent = "Start Day " + +r.day;
    }
    card.append(text, go);
    var h1 = article.querySelector("h1");
    var anchor = article.querySelector("nav.pager--top") || h1;
    if (anchor) anchor.after(card);
  }

  // ---- Wiring ------------------------------------------------------------------------

  function refresh() {
    page = null;
    var article = document.querySelector(".md-content__inner");
    document.documentElement.classList.remove("focus-mode");
    if (article && !article.dataset.progress) {
      article.dataset.progress = "1";
      var day = dayOf(location.pathname);
      if (day) buildDay(article, day);
      else if (/\/(?:index\.html)?$/.test(location.pathname) && (article.querySelector(".day-map") || /\/course\/(?:index\.html)?$/.test(location.pathname))) buildCard(article);
    }
    markLinks();
  }

  if (window.document$ && typeof window.document$.subscribe === "function") {
    window.document$.subscribe(refresh);
  } else if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", refresh);
  } else {
    refresh();
  }
})();
