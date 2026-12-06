/* Day 13 illustrations: shutting a service down from the front door inward,
 * and the two things a webhook signature proves. */
(function () {
  "use strict";
  if (typeof window === "undefined") return;
  var I = window.Illo;

  // ---- shutdown -----------------------------------------------------------------

  var PARTS = [
    ["ready", "/readyz", "LB stops sending"],
    ["api", "HTTP API", "finish requests"],
    ["grpc", "gRPC", "drain RPCs"],
    ["relay", "outbox relay", "flush last rows"],
    ["broker", "broker → enqueuer", "ack everything"],
    ["dispatch", "webhook dispatcher", "finish deliveries"],
    ["admin", "admin", "/metrics, /livez"],
    ["pools", "DB, Redis, clients", "close last"],
  ];

  function plant(stage) {
    var out = [];
    out.push(I.mini(30, 52, { tone: "blue", label: "traffic" }));
    PARTS.forEach(function (p, i) {
      var col = i % 4;
      var rowY = i < 4 ? 30 : 150;
      var x = 80 + col * 160;
      var st = i < stage ? "done" : i === stage ? "now" : "up";
      var tone = st === "done" ? "muted" : st === "now" ? "orange" : "green";
      out.push(I.box(x, rowY, 140, 60, { tone: tone, text: p[1], sub: st === "done" ? "stopped" : p[2], solid: st === "now", dashed: st === "done" }));
      if (i < PARTS.length - 1 && i !== 3) out.push(I.arrow(x + 142, rowY + 30, x + 158, rowY + 30, "illo-tone-muted"));
    });
    out.push('<path class="illo-flow" d="M640 92 C640 124 150 116 150 146"/>');
    out.push(I.text(360, 250, "upstream first: nothing stops while something upstream can still hand it work", "illo-small", "middle"));
    return I.svg(720, 262, "Shutdown stage " + (stage + 1), out.join(""), "illo__svg--scene");
  }

  function shutdown(el) {
    var says = [
      "SIGTERM. First, /readyz flips to 503 and the service waits ReadinessGrace, so the load balancer stops sending new requests.",
      "api.Shutdown lets in-flight HTTP requests finish, so the last payments and their outbox rows commit.",
      "gRPC drains its internal calls with GracefulStop, falling back to a hard Stop at the deadline.",
      "The relay flushes the last committed outbox rows into the broker.",
      "The broker waits until the enqueuer has acknowledged every message into webhook_deliveries, then the consumer closes.",
      "The dispatcher finishes the webhook deliveries already under way and marks them delivered.",
      "The admin server closes: /metrics, /readyz and /livez.",
      "Last, the broker and the database, Redis and client pools close. Nothing above still needs them.",
    ];
    I.stepper(el, {
      steps: says.map(function (s, i) { return { say: (i + 1) + ". " + s, draw: function () { return plant(i); } }; }),
    });
  }

  // ---- hmac ------------------------------------------------------------------------

  function hmac(el) {
    var out = [];
    // Sender side
    out.push(I.text(30, 22, "payd signs", "illo-box__text"));
    out.push(I.box(30, 34, 150, 44, { tone: "muted", text: "secret key", sub: "shared, never sent", rx: 8 }));
    out.push(I.box(30, 88, 150, 44, { tone: "blue", text: "\"{t}.{raw body}\"", sub: "t = unix time now", mono: true, rx: 8 }));
    out.push(I.arrow(184, 56, 232, 80, "illo-tone-muted"));
    out.push(I.arrow(184, 110, 232, 90, "illo-tone-muted"));
    out.push(I.box(236, 60, 120, 50, { tone: "orange", text: "HMAC-SHA256", rx: 8, solid: true }));
    out.push(I.arrow(358, 85, 400, 85, "illo-tone-orange"));
    out.push(I.box(404, 50, 296, 70, { tone: "blue", rx: 10 }));
    out.push(I.text(418, 74, "Payd-Signature:", "illo-small illo-mono"));
    out.push(I.text(418, 96, "t=1764581400,v1=5b1f…e9", "illo-box__text illo-mono"));
    // Receiver checks
    out.push(I.text(30, 172, "the receiver recomputes v1 and checks:", "illo-box__text"));
    var rows = [
      ["body tampered with", "v1 no longer matches", false],
      ["valid request replayed hours later", "|now − t| > 5 minutes", false],
      ["t bumped to look fresh", "v1 no longer matches: t is signed", false],
      ["untouched, on time", "hmac.Equal: constant-time compare", true],
    ];
    rows.forEach(function (r, i) {
      var y = 190 + i * 38;
      out.push(I.text(70, y + 18, r[0], "illo-small"));
      out.push(I.text(330, y + 18, r[1], "illo-small illo-mono"));
      out.push(r[2] ? I.check(44, y + 12) : I.cross(44, y + 12));
    });
    I.figure(el, I.svg(720, 346, "The sender signs the timestamp and body with a shared secret; the receiver rejects tampering, replays and bumped timestamps.", out.join(""), "illo__svg--scene"),
      "Signing the timestamp together with the raw body means one signature proves both that the body is untouched and that the request is recent.");
  }

  I.register("shutdown", shutdown);
  I.register("hmac", hmac);
})();
