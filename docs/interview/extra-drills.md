# Extra drills

Seven design drills beyond the daily S6 drills, each aimed at a cluster on
your [target companies](companies.md) list. Use them after Day 41, or
earlier once the related days are done.

Run them like the daily drills. Set a 20-minute timer. Spend two minutes
asking clarifying questions out loud, and write your own answers down. Then
talk through the design for 8–10 minutes, as if at a whiteboard. Open the
model answer only after that.

| Drill | Topic | Maps to | Days |
|---|---|---|---|
| [1](#drill-1) | Wallet service at 1,000+ TPS | PayPay, Money Forward | 10, 11, 12 |
| [2](#drill-2) | Order matching, single writer per symbol | PayPay Securities, OneBullEx | 5, 7, 12 |
| [3](#drill-3) | Live-event fan-out to millions | JioHotstar | 5, 6, 8 |
| [4](#drill-4) | Telemetry ingestion with backpressure | Infostellar, Mujin | 5, 6, 10, 12 |
| [5](#drill-5) | A Kubernetes controller's reconcile loop | Cybozu, Cisco, Mujin | 6, 7, 14 |
| [6](#drill-6) | Rate-limited LLM streaming gateway | Recursive, LegalOn | 6, 8, 9, 11 |
| [7](#drill-7) | mTLS and OIDC for internal services | HENNGE, Cisco, Cybozu | 7, 8, 9 |

---

## Drill 1 · A wallet service at 1,000+ TPS {#drill-1}

> Design a wallet and balance service that handles top-ups, peer-to-peer
> transfers and merchant payments at more than 1,000 transactions per
> second at peak. A user must never see money charged twice or lost, even
> when clients retry and services crash. Where does it break first as it
> grows?

**Maps to:** PayPay and Money Forward, in the fintech cluster on the
[target companies](companies.md) page.

??? note "Model answer"
    **What's being tested.** Whether you can get correctness right under
    concurrency and retries, and only then talk about scale. "Exactly once"
    is a trap word: the expected answer is at-least-once delivery plus
    idempotency.

    **Senior-level outline.**

    1. **Clarify.** Single currency or several? Can balances go negative?
       Read/write ratio? Is the 1,000 TPS uniform, or are there hot accounts
       (a large merchant receiving everyone's payments)? Latency target for
       a transfer?
    2. **Ledger as the source of truth.** Double-entry, immutable postings
       that sum to zero per entry. Keep a materialized balance row per
       account, updated in the same transaction as the postings, for fast
       reads and an overdraft check (`CHECK (balance >= 0)`, or a guarded
       `UPDATE ... WHERE balance >= $amount`).
    3. **Concurrency.** A transfer locks both account rows with
       `SELECT ... FOR UPDATE` in a fixed order (by account ID), so two
       opposite transfers can't deadlock. Alternatively run at
       `SERIALIZABLE` and retry on SQLSTATE `40001`. Say which one you'd
       pick and why (row locks are predictable, while serializable is simpler to
       reason about but retries under contention).
    4. **"Exactly once" for the user.** Clients send an idempotency key.
       The key, a request fingerprint and the final response are stored in
       the same transaction as the postings, under a unique constraint. A
       retry returns the stored response. A retry with a different body gets
       `422`. A concurrent duplicate gets `409`. Multi-step flows keep
       recovery points so a crashed request resumes instead of restarting.
    5. **Side effects through an outbox.** Notifications, fraud signals and
       analytics come from an outbox row written in the same transaction,
       relayed to Kafka keyed by account ID. Consumers dedupe on event ID.
    6. **Hot accounts.** A merchant account taking thousands of credits a
       second serializes on one row. Split it into N sub-accounts and credit
       a random one. Sum them for the balance. Debits from it are rarer and
       can lock all shards or draw from one with enough funds.
    7. **Scale-out.** 1,000 TPS is within reach of one well-tuned Postgres
       primary. Contention breaks first, not throughput. Beyond that, shard
       by account ID. Keep both legs of a transfer in one shard where you
       can. Across shards, use a saga with a pending state and compensating
       entries, not two-phase commit.
    8. **Reconciliation.** A scheduled job checks that postings sum to zero
       and balances match the postings, and reconciles against bank
       statements. It catches the bugs the design didn't.

    **Follow-ups to expect.**

    - *"The bank call times out after you've debited the wallet. Now
      what?"* The transfer stays pending. Retry with the same idempotency
      key, or query the bank. Reverse with a compensating entry, never a
      delete.
    - *"Can you cache balances in Redis?"* For display, with a short TTL.
      Never for the overdraft check, which reads the locked row.
    - *"Does Kafka's exactly-once solve this?"* Only for Kafka-to-Kafka
      processing. Any external side effect still needs idempotency.
    - *"How do you migrate to shards without downtime?"* Dual-read,
      move accounts in batches behind a routing table, verify with
      reconciliation.

    **C++ comparison.** Locking rows in account-ID order is the same rule
    as `std::scoped_lock` acquiring several mutexes without deadlock, moved
    into the database. An idempotency key is memoization keyed by request,
    made durable.

    **Related days.** [28](../course/day-28.md) (row locking, serializable
    retries), [32](../course/day-32.md) (idempotency keys),
    [35](../course/day-35.md) (outbox), [4](../course/day-04.md) (the
    double-entry invariant).

---

## Drill 2 · Order matching with a single writer per symbol {#drill-2}

> Design the order-matching core of an exchange that trades fractional
> shares or crypto futures 24/7. Each symbol's order book has exactly one
> writer. How do you keep it fast, recoverable after a crash, and
> deterministic, and what happens when orders arrive faster than you can
> match them?

**Maps to:** PayPay Securities and OneBullEx, in the fintech cluster on the
[target companies](companies.md) page.

??? note "Model answer"
    **What's being tested.** Single-writer design, determinism, event
    sourcing with snapshots, and backpressure. Also whether you avoid locks
    where ownership makes them unnecessary.

    **Senior-level outline.**

    1. **Clarify.** Order types (limit, market, cancel, replace)?
       Price-time priority? Number of symbols and the hottest symbol's rate?
       Latency target? Fractional quantities mean integer units at a fixed
       scale (for example quantity in 10⁻⁸ units, prices in ticks), never
       floats.
    2. **Pipeline.** Gateway (auth, validation, pre-trade checks that
       reserve the user's funds) → sequencer (assigns a per-symbol sequence
       number and writes the order to a durable log) → matching engine →
       output log of trades and book changes → settlement, market data and
       notifications.
    3. **Single writer per book.** Partition by symbol. One goroutine owns
       each order book and consumes its partition in sequence order. No
       mutex on the book at all: ownership replaces locking. Spread books
       across processes. Give the hottest symbols their own.
    4. **Determinism.** The engine is a pure function of its input
       sequence: no wall-clock reads (the sequencer stamps time), no map
       iteration order, integer arithmetic only. Then a replay produces the
       identical book and trades, which is what makes recovery and hot
       standbys work.
    5. **Event sourcing and snapshots.** The input log is the source of
       truth. Snapshot each book every N events with its sequence number.
       Recovery loads the latest snapshot and replays the rest. A standby
       replays the same log and is promoted on failure, using an epoch so
       only one engine publishes.
    6. **Backpressure.** Bounded queues between stages. When a symbol's
       queue is full, the gateway rejects new orders with a retryable
       "busy" response instead of buffering without limit. Per-account rate
       limits stop one client from starving the rest. Market data is
       conflated (latest book state) before orders are ever dropped.
    7. **Data structures and GC.** Price levels in a sorted structure (or an
       array indexed by tick when the range is dense), a FIFO per level, a
       map from order ID to order for cancels. Preallocate and reuse order
       structs to keep allocation low and GC work predictable.
    8. **Settlement.** Trades settle into a double-entry ledger idempotently
       by trade ID. Funds reserved at order entry guarantee settlement can't
       overdraw.

    **Follow-ups to expect.**

    - *"How do you fail over without matching an order twice?"* The standby
      consumes the same sequenced log. Only the leader for the current epoch
      publishes, and downstream consumers dedupe by sequence number.
    - *"What about GC pauses?"* Go's stop-the-world pauses are short, and
      most GC work is concurrent, but it costs CPU. Cut allocation on the
      hot path, set `GOMEMLIMIT`, and measure tail latency with the flight
      recorder rather than guessing.
    - *"Why not one goroutine per order?"* Ordering. Matching is inherently
      sequential per book. Concurrency comes from many books.
    - *"24/7: how do you deploy?"* Start a new engine version as a standby,
      let it catch up from the log, switch leadership at a sequence number.

    **C++ comparison.** This is the LMAX-style single-threaded engine that
    C++ and Java shops build with ring buffers. In Go, a goroutine owning
    the book and reading from a channel is the idiomatic version. Batch
    messages if channel overhead per order shows up in the profile.

    **Related days.** [13](../course/day-13.md) (goroutines and channels),
    [19](../course/day-19.md) (ownership vs locks),
    [35](../course/day-35.md) (partitions, logs, idempotent consumers),
    [10](../course/day-10.md) (allocation budgets).

---

## Drill 3 · Live-event fan-out to millions of connections {#drill-3}

> During a cricket final, millions of viewers are connected at once. Design
> the system that pushes live updates (score changes, ad markers,
> reactions) to every connected client within a couple of seconds. What
> does each connection cost in Go, and what happens to slow clients and to
> the moment the match starts?

**Maps to:** JioHotstar, in the streaming cluster on the
[target companies](companies.md) page.

??? note "Model answer"
    **What's being tested.** Connection-level resource math, the netpoller,
    tiered pub/sub, slow-consumer handling and capacity planning for a
    predictable spike.

    **Senior-level outline.**

    1. **Clarify.** Video goes through the CDN. This is the metadata and
       control channel. Message rate and size per event? Is "latest value
       wins" acceptable (scores) or must every message arrive (chat)? Peak
       concurrent connections? WebSocket, SSE, or polling a CDN-cached
       endpoint for the least interactive data?
    2. **Tiers.** Connection gateways hold client connections and know
       nothing about business logic. They subscribe to topics (a match, a
       language feed), not users, from a regional fan-out tier fed by a
       pub/sub backbone. One publish becomes one message per gateway, then
       one write per connection.
    3. **What a connection costs in Go.** One goroutine per connection is
       fine: a few KB of stack, and idle connections park on the netpoller
       without holding a thread. The real costs are per-connection buffers
       (`bufio`, TLS state, the send queue), file descriptors and TLS
       handshakes. Measure memory per connection, size gateways from it, and
       raise fd limits.
    4. **Coalescing.** For latest-value data, keep one slot per topic per
       connection and overwrite it. Send on a tick (say every 250 ms) in one
       frame. That bounds work per connection no matter how fast updates
       arrive.
    5. **Slow consumers.** Each connection has a small bounded send queue.
       If it's full, conflate or drop. If the client stays behind,
       disconnect it. The broadcaster never blocks on one client.
    6. **Load shedding.** Admission control on new connections (a token
       bucket on handshakes per gateway), feature degradation in priority
       order (turn off reactions before scores), and clients that reconnect
       with jittered exponential backoff so a gateway crash doesn't become a
       reconnect storm.
    7. **Scale ahead of the event.** Match start is a cliff of joins, and
       reactive autoscaling is too slow for it. Scale gateways and the
       backbone on a schedule from the expected audience, pre-warm load
       balancers, and load-test at the expected peak beforehand.
    8. **Observability.** Connections per gateway, send-queue depth, drops
       and disconnects for slowness, publish-to-delivery latency histograms.

    **Follow-ups to expect.**

    - *"Why topics and not per-user channels?"* Fan-out cost scales with
      gateways, not users. Per-user state lives only on the gateway that
      holds the connection.
    - *"How do you deploy gateways holding a million connections?"* Drain
      gradually: stop accepting, ask clients to reconnect elsewhere in
      batches with jitter, then exit.
    - *"Would you use an epoll library instead of goroutines?"* Only if
      profiles show goroutine stacks or per-connection buffers dominate.
      Start with the standard library and measure.

    **C++ comparison.** A C++ gateway would run an epoll loop per core with
    callback state machines. Go uses the same epoll underneath, but you
    write blocking code per connection and the netpoller turns it into
    events.

    **Related days.** [13](../course/day-13.md) (netpoller, goroutine cost),
    [16](../course/day-16.md) (cancellation, leaks),
    [22](../course/day-22.md) (TCP, deadlines, rate limiting),
    [41](../course/day-41.md) (profiling under load).

---

## Drill 4 · Telemetry ingestion with backpressure {#drill-4}

> Thousands of devices (robot controllers or ground stations) send
> telemetry over an MQTT-style protocol. Design ingestion that never loses
> an acknowledged message, keeps each device's messages in order, and
> stays healthy when the storage layer slows down.

**Maps to:** Infostellar and Mujin, in the streaming and IoT cluster on the
[target companies](companies.md) page.

??? note "Model answer"
    **What's being tested.** Backpressure end to end, delivery semantics,
    per-key ordering and an efficient storage write path.

    **Senior-level outline.**

    1. **Clarify.** Device count, message rate and size? Which data is
       critical (alarms) vs routine (metrics)? Can devices buffer while
       offline? How is the data queried afterwards?
    2. **Delivery semantics.** MQTT offers QoS 0 (at most once), 1 (at least
       once) and 2 (exactly once, with a four-step handshake). Use QoS 1
       plus deduplication by device ID and a per-device sequence number:
       cheaper than QoS 2 and correct end to end.
    3. **Pipeline.** Broker or gateway → durable log partitioned by device
       ID → consumers that batch writes to storage. Acknowledge upstream
       only after the message is durable in the log.
    4. **Backpressure.** Bounded channels between every stage. When a stage
       is full, the stage before it blocks, and at the edge you stop reading
       from the socket (TCP flow control pushes back to the device) or delay
       acknowledgements so the device's in-flight window fills. Devices
       buffer locally, sending alarms before routine data.
    5. **Batching.** Flush by size or time, whichever comes first (for
       example 500 rows or 50 ms). For Postgres, `COPY` through pgx's
       `CopyFrom` beats row-by-row inserts by a wide margin.
    6. **Dedup and ordering.** A unique key on `(device_id, seq)` with
       `ON CONFLICT DO NOTHING` makes redelivery harmless. One consumer per
       partition keeps per-device order. Late data is placed by event time,
       not arrival time.
    7. **Storage.** Time-partitioned tables so retention is dropping a
       partition, not a huge `DELETE`. Downsample old data.
    8. **Failure modes.** A consumer crash mid-batch means redelivery, which
       dedup absorbs. A poison message goes to a dead-letter queue after N
       attempts instead of blocking its partition.

    **Follow-ups to expect.**

    - *"A device's clock is wrong. Now what?"* Order by the device sequence
      number, record server receive time as well, and flag large skew.
    - *"One device floods the system."* Per-device rate limits at the edge.
      It only affects its own partition.
    - *"How do you bound memory?"* Every queue is bounded and every batch
      has a size cap, so memory is a sum you can compute.

    **C++ comparison.** A bounded lock-free ring buffer with a blocking
    producer is the C++ version of a buffered channel. In Go the channel
    gives you the blocking, the wakeups and `select` with cancellation for
    free.

    **Related days.** [13](../course/day-13.md) (channels),
    [16](../course/day-16.md) (worker pools, cancellation),
    [28](../course/day-28.md) (Postgres write path),
    [35](../course/day-35.md) (partitions, at-least-once, DLQs).

---

## Drill 5 · A Kubernetes controller's reconcile loop {#drill-5}

> Walk me through how you'd write a Kubernetes controller for a custom
> resource, say a managed database cluster. How does it learn about changes?
> What does one reconcile do? How does it behave when it crashes, runs as
> several replicas, or the resource is deleted?

**Maps to:** Cybozu, Cisco and Mujin, in the Kubernetes and IoT clusters on
the [target companies](companies.md) page.

??? note "Model answer"
    **What's being tested.** The controller pattern (level-triggered,
    idempotent reconciliation), client-go machinery, and the operational
    details that separate a demo operator from a production one.

    **Senior-level outline.**

    1. **Desired vs observed state.** The resource's `spec` is what the user
       wants. `status` is what the controller observed. The controller's job
       is to move the world towards `spec` and report in `status`.
    2. **Informers.** A shared informer lists and then watches the
       resources, keeping a local cache and calling handlers on changes.
       Reads come from the cache, not the API server.
    3. **Work queue.** Handlers only enqueue a key (`namespace/name`). The
       rate-limited work queue deduplicates keys and never hands the same
       key to two workers at once, so reconciles for one object are
       serialized.
    4. **Level-triggered reconcile.** `Reconcile(key)` reads the current
       object and its children, computes the difference from `spec`, and
       acts. It doesn't care which event triggered it, so missed or
       coalesced events are harmless. It must be idempotent: running it
       twice in a row does nothing the second time.
    5. **Errors and requeues.** Return an error to requeue with per-key
       exponential backoff. Requeue after a delay to poll slow external
       state. Conflicts on `resourceVersion` (optimistic concurrency) are
       normal: requeue and re-read.
    6. **Ownership and deletion.** Children carry owner references so the
       garbage collector removes them. External resources (a cloud disk, a
       DNS record) need a finalizer: add it first, and when
       `deletionTimestamp` is set, clean up and then remove the finalizer.
    7. **Status conditions.** `Ready`, `Progressing`, `Degraded` with
       reasons and `observedGeneration`, written through the status
       subresource, and only when they change, to avoid update loops.
    8. **High availability.** Several replicas with leader election on a
       Lease object. Only the leader reconciles. On losing the lease, cancel
       the context and stop at once.

    **Follow-ups to expect.**

    - *"Why not act on the event payload directly?"* Events can be missed,
      merged or arrive out of order. The current state can't be wrong.
    - *"How do you test it?"* Unit-test `Reconcile` against a fake client.
      Integration-test with envtest (a real API server and etcd, no
      kubelet).
    - *"The controller restarts and reconciles 10,000 objects at once."*
      Bounded worker count, the queue's rate limiter, and reconciles cheap
      enough that a full resync is routine.
    - *"controller-runtime or raw client-go?"* controller-runtime for most
      operators. Client-go when you need control over informers and queues.

    **C++ comparison.** It's an event loop with dirty flags instead of
    per-event callbacks: mark the object dirty, and later bring it fully up
    to date from current state. The same idea as coalescing redraws in a
    GUI toolkit.

    **Related days.** [16](../course/day-16.md) (context, bounded workers),
    [19](../course/day-19.md) (caches, singleflight-style dedup),
    [38](../course/day-38.md) (leases, graceful shutdown),
    [41](../course/day-41.md) (Kubernetes resources and probes).
    Cybozu's open-source operators are linked from the
    [target companies](companies.md) page.

---

## Drill 6 · A rate-limited gateway that streams LLM responses {#drill-6}

> Several internal teams call large language models through one gateway
> you own. Responses stream token by token to the caller. Design it so that
> each tenant gets a fair share of a token budget. Cancelled requests must
> stop costing money. Failures must not produce duplicated or garbled
> output.

**Maps to:** Recursive and LegalOn, in the LLM and AI cluster on the
[target companies](companies.md) page.

??? note "Model answer"
    **What's being tested.** Streaming in Go, cancellation propagation,
    rate limiting on a non-uniform cost, and retry semantics once bytes have
    reached the client.

    **Senior-level outline.**

    1. **Clarify.** Which providers? Streaming protocol to callers: SSE over
       HTTP, or gRPC server streaming? Quotas in requests per minute,
       tokens per minute, or money per day? Latency goals: time to first
       token and tokens per second?
    2. **Streaming.** Over HTTP, write `text/event-stream` and flush each
       chunk (`http.NewResponseController(w).Flush()`). A fixed
       `WriteTimeout` kills long streams, so extend the write deadline per
       chunk with the response controller instead. Over gRPC, server
       streaming gives you flow control for free.
    3. **Cancellation.** The caller's disconnect cancels `r.Context()`. Pass
       that context into the upstream request so the provider call stops
       and stops billing. Add an overall deadline and an idle timeout
       between tokens.
    4. **Token-based rate limiting.** Before calling, estimate prompt tokens
       and reserve prompt plus `max_tokens` from the tenant's bucket. When
       the stream ends, reconcile with the provider's reported usage and
       refund the difference. Across many gateway replicas, keep buckets in
       Redis (an atomic script or GCRA). Add per-tenant concurrency limits
       as a bulkhead so one tenant can't hold every upstream connection.
    5. **Cost control.** Per-tenant daily budgets, caps on `max_tokens`,
       routing to cheaper models where quality allows, caching identical
       requests, and a circuit breaker per provider with fallback.
    6. **Retries without duplicates.** Before the first byte reaches the
       caller, a retry (to the same or another provider) is invisible.
       After that, never retry transparently: the caller would see repeated
       or mixed text. Either end the stream with an error event the caller
       can act on, or give chunks IDs, buffer the generated output
       server-side, and let a reconnecting caller resume from the last ID
       (SSE's `Last-Event-ID`).
    7. **No hedging by default.** A hedged generation doubles the cost.
       Hedge only cheap, idempotent calls such as embeddings or retrieval
       lookups.
    8. **Observability.** Time to first token, tokens per second, cost per
       tenant, upstream errors per provider, OpenTelemetry spans through
       the retrieval and model calls.

    **Follow-ups to expect.**

    - *"How do you limit tokens you haven't generated yet?"* Reserve the
      maximum, settle the actual.
    - *"What happens on deploy mid-stream?"* Graceful shutdown waits for
      streams up to a cap, then sends a final event telling callers to
      resume or retry.
    - *"Slow reader?"* A bounded buffer between the upstream reader and the
      downstream writer. If it fills, the caller is too slow and the
      request is cancelled, upstream included.

    **C++ comparison.** In an async C++ proxy you'd thread a cancellation
    token through every callback by hand. In Go, `context` is in every
    standard API signature, so propagation is the default.

    **Related days.** [16](../course/day-16.md) (context, deadlines),
    [22](../course/day-22.md) (streaming responses, timeouts, token
    buckets), [25](../course/day-25.md) (breakers, gRPC streams),
    [32](../course/day-32.md) (Redis-backed limits),
    [38](../course/day-38.md) (bulkheads, shutdown).

---

## Drill 7 · mTLS plus OIDC token validation {#drill-7}

> Internal services call each other over mTLS, and each request also
> carries an OIDC access token for the end user. Design how a Go service
> validates both, including certificate rotation, signing-key rotation,
> clock skew, and what happens when the identity provider is down.

**Maps to:** HENNGE, Cisco and Cybozu, in the security and Kubernetes
clusters on the [target companies](companies.md) page.

??? note "Model answer"
    **What's being tested.** Two distinct identity layers, safe JWT
    validation, caching with stampede protection, and failure modes that
    turn into outages.

    **Senior-level outline.**

    1. **Two layers.** mTLS authenticates the calling workload (which
       service is this?), often with a SPIFFE-style ID in the certificate's
       URI SAN. The OIDC token authenticates the user or principal on whose
       behalf it's calling. Authorization uses both.
    2. **mTLS in Go.** A `tls.Config` with
       `ClientAuth: tls.RequireAndVerifyClientCert`, the internal CA in
       `ClientCAs`, TLS 1.3 minimum. Authorize from the verified peer
       certificate, not from a header. If a mesh sidecar (Istio, Envoy)
       terminates mTLS, trust its forwarded identity only on localhost.
    3. **Certificate rotation.** Short-lived certs (hours). Serve them
       through `GetCertificate` and `GetClientCertificate` callbacks that
       read an `atomic.Pointer[tls.Certificate]`, swapped when new files
       appear. Rotate the CA with an overlap period where the trust bundle
       contains both. No restarts.
    4. **Token validation.** Verify the signature with the key matching the
       token's `kid` from the provider's JWKS. Allow only the algorithms you
       expect (reject `none`, never let the token pick HMAC). Check `iss`
       exactly, `aud` contains this service, and `exp`/`nbf` with a small
       leeway (30–60 seconds) for clock skew.
    5. **JWKS caching.** Load the key set at startup and cache it. On an
       unknown `kid`, refresh, but coalesce concurrent refreshes with
       singleflight and rate-limit them, or random `kid`s become a way to
       hammer the provider. If the provider is down, keep using the cached
       keys.
    6. **Failure modes.** The identity provider's outage: cached keys keep
       working until a rotation. A provider key rotation: it publishes the
       new key before signing with it, and your unknown-`kid` refresh picks
       it up. Expired certificates: alert well before expiry, export expiry
       as a metric. Revocation: short token lifetimes, plus introspection
       for high-risk operations only.
    7. **Performance.** Signature verification costs CPU on every request,
       and the cost differs by algorithm, so benchmark the one your provider
       uses with `b.Loop`. Caching validation results by token hash until
       `exp` is possible, but it widens the window for a revoked token.

    **Follow-ups to expect.**

    - *"Why not call the provider's introspection endpoint every time?"* It
      adds latency and makes every request depend on the provider's
      availability.
    - *"Should service B forward the user's token to service C?"* Prefer
      token exchange for a narrower, audience-specific token over passing
      the original everywhere.
    - *"How do you test clock skew?"* Inject the clock into the validator
      and table-test the boundaries.

    **C++ comparison.** In C++ you'd manage OpenSSL contexts and reload
    them carefully across threads. Go's `crypto/tls` is pure Go and the
    callback hooks make hot reload a few lines with an atomic pointer.

    **Related days.** [19](../course/day-19.md) (atomics, singleflight,
    caches), [22](../course/day-22.md) (auth middleware),
    [25](../course/day-25.md) (gRPC interceptors, deadlines),
    [38](../course/day-38.md) (HMAC signatures and timestamps).
