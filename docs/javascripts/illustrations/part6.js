/* Part 6 illustrations: payd as several replicas. One picture per idea,
 * each keeping the real names in small print. */
(function () {
  "use strict";
  if (typeof window === "undefined") return;
  var I = window.Illo;

  function wide(h, label, body) { return I.svg(720, h, label, body, "illo__svg--scene"); }

  function dot(x, y, r, tone) {
    return '<g class="illo-tone-' + tone + '"><circle class="illo-box illo-box--solid" cx="' + x + '" cy="' + y + '" r="' + r + '"/></g>';
  }

  function ring(cx, cy, r) {
    return '<g class="illo-tone-muted"><circle class="illo-box" cx="' + cx + '" cy="' + cy + '" r="' + r + '" fill="none"/></g>';
  }

  // ---- Day 44: replication lag and the read-your-writes token --------------

  I.register("replica-lag", function (el) {
    var b = [];
    b.push(I.box(20, 40, 150, 64, { tone: "blue", text: "primary", sub: "LSN 42: captured" }));
    b.push(I.box(300, 40, 150, 64, { tone: "orange", text: "replica", sub: "applied LSN 41" }));
    b.push(I.arrow(172, 72, 296, 72, "illo-tone-muted", true));
    b.push(I.text(234, 62, "change log, ~100ms behind", "illo-small", "middle"));
    b.push(I.box(560, 20, 140, 46, { tone: "green", text: "writer", sub: "token: LSN 42" }));
    b.push(I.box(560, 100, 140, 46, { tone: "muted", text: "anyone else", sub: "no token" }));
    b.push(I.arrow(556, 44, 174, 60, "illo-tone-green"));
    b.push(I.arrow(556, 122, 454, 90, "illo-tone-muted"));
    b.push(I.text(20, 150, "42 > 41: the writer's read goes to the primary and sees \"captured\".", "illo-small illo-text-green"));
    b.push(I.text(20, 170, "Everyone else reads the replica and may see \"pending\" for 100ms. That's eventual consistency.", "illo-small"));
    I.figure(el, wide(190, "A primary ahead of its replica; a writer with a token reads from the primary",
      b.join("")),
      "A write returns its log position as a token. A read carrying the token goes to the replica only once the replica has applied that position.");
  });

  // ---- Day 45: two clocks disagree; the hybrid clock still orders ----------

  I.register("hlc", function (el) {
    var b = [];
    b.push(I.text(20, 36, "replica A", "illo-index"));
    b.push(I.text(20, 116, "replica B", "illo-index"));
    b.push('<g class="illo-tone-muted"><line class="illo-arrow-line" x1="100" y1="32" x2="700" y2="32"/><line class="illo-arrow-line" x1="100" y1="112" x2="700" y2="112"/></g>');
    b.push(dot(220, 32, 6, "blue"));
    b.push(I.text(220, 20, "send  wall 10:00:00.300", "illo-small illo-mono", "middle"));
    b.push(I.arrow(222, 38, 398, 106, "illo-tone-blue"));
    b.push(dot(400, 112, 6, "green"));
    b.push(I.text(400, 136, "receive  wall 10:00:00.000 (B runs 300ms slow)", "illo-small illo-mono", "middle"));
    b.push(I.text(20, 168, "Wall clocks alone: the receive is stamped before the send.", "illo-small illo-text-red"));
    b.push(I.text(20, 188, "HLC: receive = max(its wall, the sender's) with logical+1 → .300+1, after the send.", "illo-small illo-text-green"));
    I.figure(el, wide(200, "A message sent by a fast clock arrives at a slow clock", b.join("")),
      "A hybrid logical clock keeps the wall time where it can and adds a counter where it can't, so a receive is always after its send.");
  });

  // ---- Day 46: the paused leader and the fencing token ---------------------

  I.register("fencing", function (el) {
    var p1 = I.panel("Relay A holds the lease with token 7 and writes.", "token 7",
      I.box(20, 40, 70, 40, { tone: "green", text: "A", sub: "7" }) + I.box(120, 40, 64, 56, { tone: "blue", text: "outbox", sub: "max 7" }) +
      I.arrow(92, 60, 116, 60, "illo-tone-green"));
    var p2 = I.panel("A stops in a 15s GC pause. Its lease expires and B gets token 8.", "pause",
      I.box(20, 30, 70, 40, { tone: "muted", text: "A", sub: "zzz" }) + I.box(20, 84, 70, 40, { tone: "green", text: "B", sub: "8" }) +
      I.box(120, 50, 64, 56, { tone: "blue", text: "outbox", sub: "max 8" }) + I.arrow(92, 104, 116, 84, "illo-tone-green"));
    var p3 = I.panel("A wakes, still sure it leads, and writes with token 7.", "stale",
      I.box(20, 40, 70, 40, { tone: "orange", text: "A", sub: "7" }) + I.box(120, 40, 64, 56, { tone: "blue", text: "outbox", sub: "max 8" }) +
      I.arrow(92, 60, 116, 60, "illo-tone-red") + I.cross(104, 96));
    I.comic(el, [
      { svg: p1, cap: "The lease store hands each new holder a larger <b>fencing token</b>." },
      { svg: p2, cap: "A lease is a lock that expires. A paused process can't notice its own expiry." },
      { svg: p3, cap: "The resource refuses token 7 because it has seen 8. Fencing protects the data even when the leader is wrong." },
    ]);
  });

  // ---- Day 47: the hash ring ---------------------------------------------------

  I.register("hash-ring", function (el) {
    var cx = 180, cy = 120, r = 90, b = [ring(cx, cy, r)];
    var tones = ["blue", "green", "orange"];
    var names = ["payd-0", "payd-1", "payd-2"];
    for (var i = 0; i < 9; i++) {
      var a = (i * 40 + 10 * (i % 3)) * Math.PI / 180;
      b.push(dot(cx + r * Math.cos(a), cy + r * Math.sin(a), 7, tones[i % 3]));
    }
    var ka = 55 * Math.PI / 180;
    b.push(dot(cx + r * Math.cos(ka), cy + r * Math.sin(ka), 4, "red"));
    b.push(I.text(cx + (r + 16) * Math.cos(ka), cy + (r + 16) * Math.sin(ka) + 4, "m_42", "illo-small illo-mono"));
    for (var j = 0; j < 3; j++) {
      b.push(dot(380, 60 + j * 34, 7, tones[j]));
      b.push(I.text(396, 64 + j * 34, names[j] + ": 3 virtual nodes (100+ in practice)", "illo-small"));
    }
    b.push(I.text(380, 170, "A key belongs to the next node point clockwise.", "illo-small"));
    b.push(I.text(380, 190, "A new node takes over only the arcs in front", "illo-small"));
    b.push(I.text(380, 206, "of its points: about 1/N of the keys.", "illo-small"));
    I.figure(el, wide(240, "Three nodes with three points each on a hash ring", b.join("")),
      "Consistent hashing: nodes and keys hash onto the same circle.");
  });

  // ---- Day 48: moving a shard -------------------------------------------------------

  I.register("shard-move", function (el) {
    function phase(x, title, from, to, note) {
      return I.text(x + 100, 24, title, "illo-index", "middle") +
        I.box(x, 36, 90, 50, { tone: from, text: "old node" }) + I.box(x + 110, 36, 90, 50, { tone: to, text: "new node" }) +
        I.text(x + 100, 110, note, "illo-small", "middle");
    }
    var b = [
      phase(10, "1 · serving", "green", "muted", "reads and writes: old"),
      phase(250, "2 · copying", "green", "orange", "writes: both · reads: old"),
      phase(490, "3 · moved", "muted", "green", "reads and writes: new"),
      I.arrow(300, 96, 360, 96, "illo-tone-orange", true),
      I.text(20, 150, "The copy uses put-if-absent, so it never overwrites a newer value a dual write already put there.", "illo-small"),
    ];
    I.figure(el, wide(170, "Three phases of moving a shard", b.join("")),
      "Turn on dual writes first, then copy, then switch reads. The shard serves throughout.");
  });

  // ---- Day 49: quorums overlap ----------------------------------------------------

  I.register("quorum", function (el) {
    var b = [];
    var xs = [120, 260, 400];
    // The quorum outlines first, so the replicas sit on top of them.
    b.push(I.box(108, 40, 254, 90, { tone: "green", dashed: true, rx: 14 }));
    b.push(I.text(235, 34, "write quorum W = 2", "illo-small illo-text-green", "middle"));
    b.push(I.box(248, 50, 254, 90, { tone: "orange", dashed: true, rx: 14 }));
    b.push(I.text(375, 156, "read quorum R = 2", "illo-small illo-text-orange", "middle"));
    for (var i = 0; i < 3; i++) b.push(I.box(xs[i], 60, 90, 50, { tone: i === 2 ? "muted" : "blue", text: "replica " + (i + 1), sub: i === 2 ? "old value" : "new value", solid: true }));
    b.push(I.text(540, 70, "N = 3, R + W = 4 > 3", "illo-index"));
    b.push(I.text(540, 92, "every read set shares a replica", "illo-small"));
    b.push(I.text(540, 108, "with every write set", "illo-small"));
    b.push(I.text(540, 130, "newest version wins, and the read", "illo-small"));
    b.push(I.text(540, 146, "repairs replica 3", "illo-small"));
    I.figure(el, wide(180, "Read and write quorums of two out of three overlap", b.join("")),
      "With R + W > N a read always reaches at least one replica that took the latest acknowledged write.");
  });

  // ---- Day 50: Raft terms and votes ------------------------------------------------

  I.register("raft-election", function (el) {
    var b = [];
    b.push(I.box(20, 50, 110, 56, { tone: "muted", text: "follower", sub: "hears heartbeats" }));
    b.push(I.box(300, 50, 110, 56, { tone: "orange", text: "candidate", sub: "term+1, votes for self" }));
    b.push(I.box(580, 50, 110, 56, { tone: "green", text: "leader", sub: "sends heartbeats" }));
    b.push(I.arrow(132, 70, 296, 70, "illo-tone-orange"));
    b.push(I.text(214, 60, "no heartbeat for 150–300ms", "illo-small", "middle"));
    b.push(I.arrow(412, 70, 576, 70, "illo-tone-green"));
    b.push(I.text(494, 60, "votes from a majority", "illo-small", "middle"));
    b.push(I.arrow(296, 96, 134, 96, "illo-tone-muted", true));
    b.push(I.text(214, 116, "sees a higher term or a leader", "illo-small", "middle"));
    b.push(I.arrow(576, 100, 134, 104, "illo-tone-muted", true));
    b.push(I.text(420, 140, "sees a higher term", "illo-small", "middle"));
    b.push(I.text(20, 176, "One vote per node per term, saved to disk before replying: at most one leader per term.", "illo-small"));
    I.figure(el, wide(190, "Raft's three roles and the transitions between them", b.join("")), "Every node is in one of three roles; terms only move forward.");
  });

  // ---- Day 51: the replicated log ----------------------------------------------------

  I.register("raft-log", function (el) {
    var b = [];
    var rows = [["leader", [1, 1, 2, 3, 3], 5], ["follower 2", [1, 1, 2, 3], 4], ["follower 3", [1, 1, 2], 3]];
    rows.forEach(function (row, ri) {
      var y = 30 + ri * 50;
      b.push(I.text(20, y + 24, row[0], "illo-index"));
      row[1].forEach(function (term, i) {
        b.push(I.box(130 + i * 70, y, 60, 36, { tone: i < 4 ? "green" : "orange", text: "t" + term, sub: "#" + (i + 1), mono: true, rx: 4 }));
      });
    });
    b.push('<g class="illo-tone-green"><line class="illo-arrow-line is-dashed" x1="465" y1="20" x2="465" y2="170"/></g>');
    b.push(I.text(130, 186, "commit index 4: on 2 of 3, from the current term; #5 is only on the leader", "illo-small illo-text-green"));
    I.figure(el, wide(200, "Three logs; the first four entries are committed", b.join("")),
      "An entry is committed once a majority stores it. Follower 3 is behind; the leader keeps sending until it catches up.");
  });

  // ---- Day 53: a saga and its compensations ------------------------------------------

  I.register("saga", function (el) {
    var steps = ["hold", "bank", "settle", "notify"];
    var b = [];
    steps.forEach(function (s, i) {
      var x = 30 + i * 170;
      b.push(I.box(x, 40, 120, 44, { tone: i < 2 ? "green" : i === 2 ? "red" : "muted", text: s, mono: true }));
      if (i < 3) b.push(I.arrow(x + 122, 62, x + 166, 62, i < 2 ? "illo-tone-green" : "illo-tone-muted"));
      if (i <= 2) b.push(I.box(x, 120, 120, 36, { tone: "orange", text: "undo " + s, mono: true, dashed: true }));
    });
    b.push(I.cross(456, 100));
    b.push(I.arrow(370, 138, 324, 138, "illo-tone-orange"));
    b.push(I.arrow(200, 138, 154, 138, "illo-tone-orange"));
    b.push(I.text(30, 190, "settle failed: undo settle (it may have half happened), then bank, then hold. Each step's key stays the same on every retry.", "illo-small"));
    I.figure(el, wide(206, "A four-step refund saga compensating after the third step fails", b.join("")),
      "No global transaction: each step commits locally, and a failure runs the compensations backwards.");
  });

  // ---- Day 55: shedding at the door --------------------------------------------------

  I.register("shed", function (el) {
    var b = [];
    b.push(I.box(300, 30, 160, 120, { tone: "blue", text: "", rx: 10 }));
    b.push(I.text(380, 24, "in flight (max 4)", "illo-small", "middle"));
    for (var i = 0; i < 4; i++) b.push(I.mini(320 + i * 34, 80, { tone: "green", mood: "calm" }));
    b.push(I.text(190, 24, "queue (max 3, 100ms)", "illo-small", "middle"));
    for (var j = 0; j < 3; j++) b.push(I.mini(150 + j * 34, 80, { tone: "orange", mood: "wait" }));
    for (var k = 0; k < 3; k++) b.push(I.mini(30 + k * 30, 80, { tone: "red", mood: "wait" }));
    b.push(I.text(60, 130, "503, Retry-After: 1", "illo-small illo-text-red", "middle"));
    b.push(I.arrow(268, 90, 296, 90, "illo-tone-muted"));
    b.push(I.text(490, 70, "a fast no is cheap;", "illo-small"));
    b.push(I.text(490, 88, "a slow yes times out anyway", "illo-small"));
    b.push(I.text(490, 106, "and the client retries", "illo-small"));
    I.figure(el, wide(160, "Requests in flight, a short queue, and refused requests", b.join("")),
      "Load shedding: cap the work in flight, queue a little, refuse the rest at once.");
  });

  // ---- Day 56: gossip spreads ----------------------------------------------------------

  I.register("gossip", function (el) {
    var b = [];
    var pos = [[80, 100], [200, 40], [200, 160], [340, 70], [340, 150], [470, 40], [470, 160], [600, 100]];
    var round = [1, 1, 1, 2, 2, 3, 3, 3];
    var edges = [[0, 1], [0, 2], [1, 3], [2, 4], [3, 5], [4, 6], [3, 7]];
    edges.forEach(function (e) {
      b.push(I.arrow(pos[e[0]][0] + 12, pos[e[0]][1], pos[e[1]][0] - 12, pos[e[1]][1], "illo-tone-blue"));
    });
    pos.forEach(function (p, i) {
      b.push(dot(p[0], p[1], 12, i === 0 ? "red" : "blue"));
      b.push(I.text(p[0], p[1] + 30, i === 0 ? "news" : "round " + round[i], "illo-small", "middle"));
    });
    b.push(I.text(20, 220, "Each node tells two random others each round: everyone knows within O(log N) rounds.", "illo-small"));
    I.figure(el, wide(232, "News spreading through eight nodes by gossip in three rounds", b.join("")),
      "Gossip: no coordinator, and losing any one message doesn't matter.");
  });

  // ---- Day 57: burn rate windows -------------------------------------------------------

  I.register("burn-rate", function (el) {
    var b = [];
    b.push('<g class="illo-tone-muted"><line class="illo-arrow-line" x1="40" y1="160" x2="700" y2="160"/></g>');
    b.push(I.text(40, 180, "−1h", "illo-small illo-mono"));
    b.push(I.text(680, 180, "now", "illo-small illo-mono"));
    b.push(I.box(40, 40, 640, 118, { tone: "orange", dashed: true, rx: 6 }));
    b.push(I.text(48, 34, "long window, 1h: burn > 14.4? the problem is big enough", "illo-small illo-text-orange"));
    b.push(I.box(620, 20, 60, 140, { tone: "green", dashed: true, rx: 6 }));
    b.push(I.box(530, 70, 84, 80, { tone: "red", text: "10% errors", sub: "bad deploy", solid: true }));
    b.push(I.text(690, 16, "short, 5m: still happening?", "illo-small illo-text-green", "end"));
    I.figure(el, wide(196, "A one-hour and a five-minute window over the same errors", b.join("")),
      "Page only when both windows burn too fast: big enough to matter, and still going on.");
  });
})();
