/* Day 12 illustrations: two systems can't commit together, so the event goes
 * into the same transaction as the data and a relay delivers it later. */
(function () {
  "use strict";
  if (typeof window === "undefined") return;
  var I = window.Illo;

  function db(x, y, label, tone) {
    return '<g class="illo-tone-' + (tone || "blue") + '"><path class="illo-db" d="M' + x + " " + (y + 10) + " a32 9 0 0 0 64 0 v46 a32 9 0 0 1 -64 0 z\"/>" +
      '<ellipse class="illo-db__top" cx="' + (x + 32) + '" cy="' + (y + 10) + '" rx="32" ry="9"/></g>' +
      I.text(x + 32, y + 42, label, "illo-index", "middle");
  }

  function broker(x, y, tone) {
    return I.box(x, y, 64, 56, { tone: tone || "blue", text: "broker", rx: 8 });
  }

  // ---- dual-write-comic -----------------------------------------------------------

  function dualWrite(el) {
    var p1 = I.panel("Commit to Postgres, then publish: the commit succeeds.", "option A",
      db(20, 40, "COMMIT ok", "green") + broker(120, 44) + I.check(52, 116));
    var p2 = I.panel("The process dies before publishing. The customer is charged and no webhook ever goes out.", "crash",
      db(20, 40, "charged", "green") + broker(120, 44, "muted") +
      I.arrow(90, 72, 116, 72, "illo-tone-red", true) + I.cross(103, 104) + I.text(10, 132, "no event, ever", "illo-small illo-text-red"));
    var p3 = I.panel("Publish first, then commit: the commit fails and a webhook announces a payment that never happened.", "option B",
      broker(20, 44, "green") + db(120, 40, "ROLLBACK", "red") +
      I.arrow(88, 72, 116, 72, "illo-tone-muted") + I.text(10, 132, "event for a ghost payment", "illo-small illo-text-red"));
    var p4 = I.panel("Write the event into an outbox table in the same transaction. One commit, all or nothing.", "the outbox",
      I.box(16, 34, 168, 80, { tone: "green", rx: 10 }) + I.text(28, 52, "one transaction", "illo-index") +
      I.box(28, 60, 70, 22, { tone: "blue", text: "payments", rx: 4, mono: true }) +
      I.box(104, 60, 70, 22, { tone: "blue", text: "ledger", rx: 4, mono: true }) +
      I.box(28, 86, 146, 22, { tone: "orange", text: "outbox row", rx: 4, mono: true }) + I.check(176, 128));
    I.comic(el, [
      { svg: p1, cap: "Option A: commit the payment to Postgres, then call <code>broker.Publish</code>." },
      { svg: p2, cap: "The process dies between the two. The customer is charged, and the webhook never goes out." },
      { svg: p3, cap: "Option B, publish first: now a rollback leaves a webhook for a payment that never captured." },
      { svg: p4, cap: "Two systems with no shared commit can't be made atomic by ordering or retries. So write the event to an <code>outbox</code> table inside the same transaction." },
    ]);
  }

  // ---- outbox stepper ---------------------------------------------------------------

  function outbox(o) {
    var out = [];
    out.push(I.box(20, 20, 300, 170, { tone: o.tx || "muted", rx: 12 }));
    out.push(I.text(34, 42, o.txLabel || "BEGIN … COMMIT", "illo-box__text illo-mono"));
    out.push(I.box(34, 56, 272, 30, { tone: "blue", text: "UPDATE payments … captured", mono: true, rx: 5 }));
    out.push(I.box(34, 94, 272, 30, { tone: "blue", text: "INSERT ledger entries", mono: true, rx: 5 }));
    out.push(I.box(34, 132, 272, 44, { tone: o.row || "orange", text: "INSERT INTO outbox", sub: o.rowSub || "published_at: NULL", mono: true, rx: 5 }));
    if (o.relay) {
      out.push(I.box(380, 30, 140, 56, { tone: o.relay, text: "relay", sub: o.relaySub, rx: 8 }));
      out.push(I.arrow(310, 150, 378, 70, "illo-tone-" + o.relay));
    }
    if (o.relay2) out.push(I.box(380, 100, 140, 56, { tone: "muted", text: "second relay", sub: "skips locked rows", rx: 8 }));
    if (o.broker) {
      out.push(broker(580, 30, o.broker));
      out.push(I.arrow(520, 58, 576, 58, "illo-tone-" + o.broker));
    }
    if (o.consumer) {
      out.push(I.box(540, 140, 160, 56, { tone: "green", text: "webhooks group", sub: "ON CONFLICT DO NOTHING", rx: 8 }));
      out.push(I.arrow(612, 86, 612, 136, "illo-tone-green"));
    }
    if (o.note) out.push(I.text(20, 226, o.note, "illo-small" + (o.noteTone ? " " + o.noteTone : "")));
    return I.svg(720, 240, o.label, out.join(""), "illo__svg--scene");
  }

  function outboxSteps(el) {
    var steps = [
      { say: "One transaction updates the payment, posts the ledger entries and inserts the event into the outbox table.",
        o: { txLabel: "BEGIN", label: "Three writes in one transaction", note: "nothing is visible to anyone yet" } },
      { say: "COMMIT makes all three durable together, or a failure rolls all three back. There's no moment where one exists without the others.",
        o: { tx: "green", txLabel: "COMMIT", label: "Committed together", note: "the event can't be lost and can't get ahead of the data" } },
      { say: "After the commit, the relay wakes and drains unpublished rows with FOR UPDATE SKIP LOCKED. A second relay skips rows the first has locked instead of waiting or double-sending.",
        o: { tx: "green", txLabel: "COMMIT", relay: "orange", relaySub: "FOR UPDATE SKIP LOCKED", relay2: true, label: "The relay locks unpublished rows" } },
      { say: "The relay publishes to the broker; the webhooks consumer group turns each event into a delivery row, deduplicated by ON CONFLICT DO NOTHING.",
        o: { tx: "green", txLabel: "COMMIT", relay: "orange", relaySub: "publishing", broker: "green", consumer: true, label: "Published and consumed" } },
      { say: "Finally the relay sets published_at. If it crashes just before, the row is published again on restart: delivery is at least once, so consumers must be idempotent.",
        o: { tx: "green", txLabel: "COMMIT", row: "green", rowSub: "published_at: now()", relay: "green", relaySub: "marked published", broker: "green", consumer: true,
          note: "crash before this update → published twice → the consumer dedupes", label: "Marked published" } },
    ];
    I.stepper(el, { steps: steps.map(function (s) { return { say: s.say, draw: function () { return outbox(s.o); } }; }) });
  }

  I.register("dual-write-comic", dualWrite);
  I.register("outbox", outboxSteps);
})();
