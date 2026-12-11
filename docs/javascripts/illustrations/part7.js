/* Part 7 illustrations: the architectures in the system design model
 * answers. Boxes keep the real component names. */
(function () {
  "use strict";
  if (typeof window === "undefined") return;
  var I = window.Illo;

  function wide(h, label, body) { return I.svg(720, h, label, body, "illo__svg--scene"); }

  // ---- Day 58: payd at ten times the traffic ---------------------------------

  I.register("payd-10x", function (el) {
    var b = [];
    b.push(I.box(10, 100, 90, 50, { tone: "muted", text: "merchants" }));
    b.push(I.box(130, 100, 90, 50, { tone: "muted", text: "load", sub: "balancer" }));
    b.push(I.box(250, 70, 130, 110, { tone: "blue", text: "payd × 10–20", sub: "stateless" }));
    b.push(I.box(250, 200, 130, 40, { tone: "orange", text: "Redis", sub: "shared rate limit" }));
    b.push(I.box(420, 20, 140, 44, { tone: "green", text: "directory", sub: "merchant → partition" }));
    b.push(I.box(420, 80, 140, 36, { tone: "green", text: "Postgres p1" }));
    b.push(I.box(420, 124, 140, 36, { tone: "green", text: "Postgres p2" }));
    b.push(I.box(420, 168, 140, 36, { tone: "red", text: "p3: marketplace", sub: "" }));
    b.push(I.text(490, 218, "balance split into N sub-accounts", "illo-small illo-text-red", "middle"));
    b.push(I.box(600, 80, 110, 50, { tone: "blue", text: "Kafka", sub: "by merchant" }));
    b.push(I.box(600, 150, 110, 50, { tone: "blue", text: "webhooks", sub: "consumer group" }));
    b.push(I.box(250, 6, 130, 44, { tone: "muted", text: "banks", sub: "a bulkhead each" }));
    b.push(I.arrow(102, 125, 126, 125, "illo-tone-muted"));
    b.push(I.arrow(222, 125, 246, 125, "illo-tone-muted"));
    b.push(I.arrow(315, 182, 315, 198, "illo-tone-orange"));
    b.push(I.arrow(382, 100, 416, 44, "illo-tone-green"));
    b.push(I.arrow(382, 125, 416, 125, "illo-tone-green"));
    b.push(I.arrow(315, 68, 315, 54, "illo-tone-muted", true));
    b.push(I.arrow(562, 98, 596, 104, "illo-tone-blue", true));
    b.push(I.text(578, 92, "outbox", "illo-small", "middle"));
    b.push(I.arrow(655, 132, 655, 148, "illo-tone-blue"));
    I.figure(el, wide(250, "payd scaled out: stateless replicas, partitioned Postgres, Kafka for events",
      b.join("")),
      "Change only what the numbers force: replicas share state through Redis and Postgres, data is partitioned by merchant, and the hot merchant's balance is split.");
  });

  // ---- Day 59: the notification pipeline ------------------------------------------

  I.register("notify", function (el) {
    var b = [];
    b.push(I.box(10, 90, 100, 56, { tone: "muted", text: "services", sub: "via outbox" }));
    b.push(I.box(140, 90, 90, 56, { tone: "blue", text: "Kafka" }));
    b.push(I.box(260, 80, 120, 76, { tone: "blue", text: "router", sub: "recipients, dedupe key" }));
    var qs = [["sms.critical", "red"], ["email.transactional", "orange"], ["email.bulk", "muted"], ["push", "orange"]];
    qs.forEach(function (q, i) {
      var y = 14 + i * 54;
      b.push(I.box(420, y, 150, 40, { tone: q[1], text: q[0], mono: true, rx: 4 }));
      b.push(I.arrow(382, 118, 416, y + 20, "illo-tone-" + (q[1] === "muted" ? "muted" : q[1])));
      b.push(I.arrow(572, y + 20, 600, y + 20, "illo-tone-muted"));
    });
    b.push(I.box(604, 14, 106, 202, { tone: "green", text: "workers", sub: "prefs, rate, breaker" }));
    b.push(I.text(10, 240, "each queue has its own workers and provider budget: a bulk backlog can't delay an OTP", "illo-small"));
    b.push(I.arrow(112, 118, 136, 118, "illo-tone-muted"));
    b.push(I.arrow(232, 118, 256, 118, "illo-tone-blue"));
    I.figure(el, wide(250, "Events flow through a router into per-channel, per-priority queues and workers", b.join("")),
      "Separate queues by channel and priority; check preferences at send time; deduplicate by event, channel and recipient.");
  });

  // ---- Day 60: the job queue --------------------------------------------------------

  I.register("job-queue", function (el) {
    var b = [];
    b.push(I.box(10, 40, 110, 50, { tone: "muted", text: "clients", sub: "enqueue + key" }));
    b.push(I.box(10, 150, 110, 50, { tone: "orange", text: "scheduler", sub: "every replica" }));
    b.push(I.box(170, 40, 100, 50, { tone: "blue", text: "API" }));
    b.push(I.box(320, 60, 170, 120, { tone: "green", text: "jobs table", sub: "ready · running · dead" }));
    b.push(I.text(405, 200, "unique (tenant, key) and (schedule, due time)", "illo-small", "middle"));
    b.push(I.box(560, 40, 150, 50, { tone: "blue", text: "workers", sub: "SKIP LOCKED + lease" }));
    b.push(I.box(560, 130, 150, 50, { tone: "muted", text: "handlers", sub: "idempotent by job ID" }));
    b.push(I.arrow(122, 65, 166, 65, "illo-tone-muted"));
    b.push(I.arrow(272, 65, 316, 85, "illo-tone-blue"));
    b.push(I.arrow(122, 175, 316, 150, "illo-tone-orange"));
    b.push(I.arrow(556, 65, 494, 90, "illo-tone-blue"));
    b.push(I.text(525, 60, "claim", "illo-small", "middle"));
    b.push(I.arrow(635, 92, 635, 126, "illo-tone-muted"));
    b.push(I.arrow(556, 160, 494, 150, "illo-tone-green", true));
    b.push(I.text(635, 198, "finish: where attempt = n", "illo-small", "middle"));
    I.figure(el, wide(220, "Clients and the scheduler insert jobs; workers claim them with leases", b.join("")),
      "Durable rows, leases that expire, attempt numbers as fencing, and unique keys that make duplicate enqueues and firings vanish.");
  });
})();
