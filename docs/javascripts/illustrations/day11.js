/* Day 11 illustrations: an idempotency key turns a retry into a replay, and
 * TTL jitter spreads cache expiries out. */
(function () {
  "use strict";
  if (typeof window === "undefined") return;
  var I = window.Illo;

  // ---- idem-comic ---------------------------------------------------------------

  function client(x, y, mood) { return I.person(x, y, mood); }

  function server(x, y, label, tone) {
    return I.box(x, y, 70, 84, { tone: tone || "blue", text: "payd", sub: label, rx: 8 });
  }

  function idemComic(el) {
    var p1 = I.panel("The client posts a payment with key k1. payd charges the card, but the response is lost.", "POST /v1/payments",
      client(30, 60, "calm") + server(120, 30, "charged", "green") +
      I.arrow(58, 50, 116, 50, "illo-tone-blue") + I.text(60, 40, "k1", "illo-index illo-mono") +
      I.arrow(116, 96, 58, 96, "illo-tone-red", true) + I.cross(86, 118));
    var p2 = I.panel("The client sees a timeout and retries with the same key.", "504, retry",
      client(30, 60, "worried") + server(120, 30, "k1: done") +
      I.arrow(58, 60, 116, 60, "illo-tone-blue") + I.text(62, 50, "k1 again", "illo-index illo-mono"));
    var p3 = I.panel("payd finds k1 completed with the same request fingerprint and replays the stored response. No second charge.", "replay",
      client(30, 60, "happy") + server(120, 30, "replay 201") +
      I.arrow(116, 70, 58, 70, "illo-tone-green") + I.text(10, 132, "stored 201 replayed", "illo-small") + I.check(176, 126));
    var p4 = I.panel("A different body with the same key gets 422; the same key while the first call still runs gets 409.", "misuse",
      server(16, 30, "k1") +
      I.box(100, 32, 92, 30, { tone: "red", text: "422 mismatch", rx: 6, mono: true }) +
      I.box(100, 72, 92, 30, { tone: "orange", text: "409 in flight", rx: 6, mono: true }) +
      I.text(100, 124, "body / timing", "illo-index"));
    I.comic(el, [
      { svg: p1, cap: "The client sends <code>Idempotency-Key: k1</code>. <code>payd</code> charges the card, but the response never arrives." },
      { svg: p2, cap: "After a <code>504</code> the client retries, with the <b>same</b> key." },
      { svg: p3, cap: "<code>payd</code> finds <code>k1</code> already completed with the same fingerprint and replays the stored status and body. The card is charged once." },
      { svg: p4, cap: "Reusing <code>k1</code> with a different body gets <code>422</code>. Retrying while the first call is still running gets <code>409</code>." },
    ], "Bank-side keys only stop double charges at the bank. The key table at payd's edge stops a second payment row.");
  }

  // ---- ttl-jitter ----------------------------------------------------------------

  function ttlJitter(el) {
    var out = [];
    var X0 = 60;
    var X1 = 690;
    var keys = 16;
    function row(y0, title, offsets, tone) {
      out.push(I.text(X0, y0, title, "illo-box__text"));
      out.push('<line class="illo-grid" x1="' + X0 + '" y1="' + (y0 + 90) + '" x2="' + X1 + '" y2="' + (y0 + 90) + '"/>');
      out.push(I.text(X0, y0 + 108, "deploy: all keys warmed", "illo-index"));
      out.push(I.text(X0 + 360, y0 + 108, "TTL", "illo-index", "middle"));
      var counts = {};
      offsets.forEach(function (o) {
        var b = Math.floor(o / 20);
        counts[b] = (counts[b] || 0) + 1;
      });
      Object.keys(counts).forEach(function (b) {
        var h = counts[b] / keys * 70;
        var x = X0 + 360 + Number(b) * 20;
        out.push('<g class="illo-tone-' + tone + '"><rect class="illo-box illo-box--solid" x="' + x + '" y="' + (y0 + 90 - h) + '" width="18" height="' + h + '" rx="2"/></g>');
      });
      out.push(I.text(X1, y0 + 20, "misses hitting Postgres", "illo-small", "end"));
    }
    var none = [];
    var jit = [];
    for (var i = 0; i < keys; i++) {
      none.push(0);
      jit.push((i * 37) % 240); // spread across [0, jitter): fixed so the picture doesn't change
    }
    row(20, "TTL only: every key expires at the same moment", none, "red");
    row(160, "TTL + rand(jitter): expiries spread out", jit, "green");
    I.figure(el, I.svg(720, 290, "Without jitter all keys expire at once; with jitter their expiries spread over the jitter window.", out.join(""), "illo__svg--scene"),
      "Keys warmed together expire together, and every miss lands on Postgres in the same instant. <code>JitterTTL</code> adds a random offset in <code>[0, jitter)</code>, so expiries, and the misses, spread out.");
  }

  I.register("idem-comic", idemComic);
  I.register("ttl-jitter", ttlJitter);
})();
