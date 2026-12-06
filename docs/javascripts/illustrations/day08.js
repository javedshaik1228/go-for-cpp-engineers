/* Day 8 illustrations: middleware wraps the router like layers of an onion,
 * and each server timeout bounds one stretch of a connection's life. */
(function () {
  "use strict";
  if (typeof window === "undefined") return;
  var I = window.Illo;

  var LAYERS = [
    ["RequestID", "first, so every log line has the ID", "blue"],
    ["Observe", "sees the final status of everything inside", "blue"],
    ["Recover", "inside Observe, so a panic is still counted", "blue"],
    ["Authenticate", "puts the merchant in the context", "blue"],
    ["RateLimit", "needs the merchant, so it's innermost", "blue"],
  ];

  function onion(el) {
    var out = [];
    var x = 20;
    var y = 14;
    var w = 470;
    var h = 300;
    LAYERS.forEach(function (l, i) {
      out.push('<g class="illo-tone-' + l[2] + '"><rect class="illo-layer" x="' + x + '" y="' + y + '" width="' + w + '" height="' + h + '" rx="' + (24 - i * 2) + '"/></g>');
      out.push(I.text(x + 14, y + 22, l[0], "illo-layer__name"));
      out.push(I.text(510, 40 + i * 44, l[0], "illo-box__text illo-mono"));
      out.push(I.text(510, 56 + i * 44, l[1], "illo-small"));
      x += 26;
      y += 30;
      w -= 52;
      h -= 60;
    });
    out.push(I.box(x, y, w, h, { tone: "muted", text: "mux", sub: "your handlers", mono: true, solid: true }));
    out.push(I.arrow(0, 150, x - 4, 150, "illo-tone-blue"));
    out.push(I.arrow(x - 4, 186, 0, 186, "illo-tone-green", true));
    out.push(I.text(4, 142, "request in", "illo-index"));
    out.push(I.text(4, 202, "status out", "illo-index"));
    out.push(I.text(510, 276, "Chain(mux, A, B, C)", "illo-box__text illo-mono"));
    out.push(I.text(510, 294, "builds A(B(C(mux))): first is outermost", "illo-small"));
    I.figure(el, I.svg(740, 330, "Five middleware layers wrap the router: RequestID outermost, then Observe, Recover, Authenticate and RateLimit around the mux.", out.join(""), "illo__svg--scene"),
      "Each middleware is a function that wraps the next handler. A request travels in through every layer to the mux, and the response travels back out through the same layers in reverse.");
  }

  // ---- server-timeouts -------------------------------------------------------

  function timeouts(el) {
    var out = [];
    // The connection's timeline: x positions of its phases.
    var X = { start: 40, headers: 170, body: 290, handler: 480, idle: 690 };
    var Y = 40;
    var phases = [
      [X.start, X.headers, "request line + headers", "blue"],
      [X.headers, X.body, "body", "blue"],
      [X.body, X.handler, "handler runs, writes response", "blue"],
      [X.handler, X.idle, "keep-alive: waiting for the next request", "muted"],
    ];
    phases.forEach(function (p) {
      out.push(I.box(p[0], Y, p[1] - p[0] - 2, 40, { tone: p[3], text: p[2], rx: 4 }));
    });
    out.push(I.text(X.start, Y - 10, "one HTTP/1.1 connection, time →", "illo-small"));
    var bars = [
      ["ReadHeaderTimeout", "5s", X.start, X.headers, "blue"],
      ["ReadTimeout", "10s", X.start, X.body, "blue"],
      ["WriteTimeout", "30s", X.headers, X.handler, "blue"],
      ["IdleTimeout", "120s", X.handler, X.idle, "muted"],
    ];
    bars.forEach(function (b, i) {
      var y = 118 + i * 46;
      out.push('<g class="illo-tone-' + b[4] + '"><line class="illo-span" x1="' + b[2] + '" y1="' + y + '" x2="' + b[3] + '" y2="' + y + '"/>' +
        '<line class="illo-span__cap" x1="' + b[2] + '" y1="' + (y - 7) + '" x2="' + b[2] + '" y2="' + (y + 7) + '"/>' +
        '<line class="illo-span__cap" x1="' + b[3] + '" y1="' + (y - 7) + '" x2="' + b[3] + '" y2="' + (y + 7) + '"/></g>');
      out.push(I.text(b[2], y - 10, b[0] + "  " + b[1] + " in payd", "illo-small illo-mono"));
    });
    out.push(I.text(40, 318, "Every field defaults to 0, and 0 means no limit: a client that sends one header byte", "illo-small"));
    out.push(I.text(40, 336, "every few seconds (Slowloris) holds a goroutine and a file descriptor forever.", "illo-small"));
    I.figure(el, I.svg(720, 350, "A connection's timeline with the span each server timeout bounds.", out.join(""), "illo__svg--scene"),
      "Each timeout bounds one stretch of a connection's life. <code>WriteTimeout</code> stops writes, not your handler: give the handler its own deadline through the request context.");
  }

  I.register("middleware-onion", onion);
  I.register("server-timeouts", timeouts);
})();
