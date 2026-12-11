# Day 59 · System design: a rate limiter and a notification service

Two of the most common design prompts, back to back. The rate limiter is
a warm-up you've already built (Day 54), so you practise saying it in ten
minutes flat. The notification service is new: a fan-out problem where
the hard parts are delivery guarantees, third-party limits and people's
preferences.

| | Session | What you do |
|---|---|---|
| S1 | [Learn](#s1-learn) | The rate limiter in ten minutes. What makes notifications hard |
| S2 | [Design](#s2-design) | A notification service for a payments company |
| S3 | [Finish and explain](#s3-finish-and-explain) | Present both out loud, then compare with the model answers |

**By the end of today** you can give a crisp rate-limiter answer from
memory. And you can design a notification pipeline that sends each message
once, in time, to the channels a user wants.

| You built in `payd` | Today it becomes |
|---|---|
| Webhook delivery with leases, backoff and a dead-letter queue (Days 38–39) | Delivery to email, SMS and push providers |
| The outbox and a partitioned broker (Days 35–36) | The event stream that triggers notifications |
| Idempotency keys (Day 32) | Deduplicating notifications across retries |

---

## S1 · Learn {#s1-learn}

20 minutes. Read, and run the snippets that look surprising.

### The rate limiter in ten minutes

Interviewers ask this one constantly, often as the first half of a round.
Practise this order until it takes ten minutes:

1. **Clarify:** limit per what (user, API key, IP)? Which limits (100 per
   second, 10,000 per day)? Hard or soft? What happens to refused requests?
2. **Algorithms, in one sentence each:**

    - fixed window: simple, bursts at window edges
    - sliding log: exact, memory per request
    - sliding window counter: two counters, approximate, cheap
    - token bucket or GCRA: bursts plus a sustained rate, one value per key.

    Pick token bucket/GCRA and say why.

3. **Where it runs:** a middleware in each service, or the API gateway.
4. **Shared state:** Redis, with the read-compare-write in one Lua script
   for atomicity, Redis's clock, TTL on keys.
5. **Failure:** tight timeout, fall back to local shares. Fail closed only
   for security limits.
6. **Response:** 429 with `Retry-After` and limit headers.
7. **Scale:** shard keys across Redis nodes. For very hot keys, local
   token leasing.

Day 54's model answer is the long form. Say it out loud once now with a
timer before you move on.

### What makes notifications hard

A notification service turns events ("payment succeeded", "payout
failed") into messages on channels (email, SMS, push, webhooks, in-app).
It sounds like a loop over a list. The hard parts:

- **Delivery guarantees.** Every provider call can time out after
  sending. At-least-once delivery plus **deduplication** by a key
  (`event ID + channel + recipient`) is the realistic goal. True
  exactly-once to an SMS gateway doesn't exist.
- **Third-party limits.** Email and SMS providers rate-limit you, charge
  per message, and go down. Each provider needs its own queue, rate limit,
  retries and circuit breaker, so one slow provider can't block the rest
  (bulkheads again).
- **Priorities.** A one-time passcode must arrive in seconds. A marketing
  digest can wait an hour. Separate queues, not one queue with a priority
  field that the backlog ignores.
- **Preferences and compliance.** Users opt out per channel and type.
  Quiet hours by time zone. Legal requirements (unsubscribe links, no SMS
  marketing without consent). Checked at send time, not at enqueue time,
  because preferences change.
- **Fan-out.** "Notify every merchant of a maintenance window" is one event
  to 100,000 messages. Fan out through the queue in batches, not in the
  request that triggered it.
- **Templates and localisation**, versioned, rendered at send time.

---

## S2 · Design {#s2-design}

20 minutes.

### The prompt {#s2-the-prompt}

> Design the notification service for a payments company. Other services
> publish events such as `payment.succeeded`, `payout.failed` and
> `login.otp`. Merchants and their staff receive notifications by email,
> SMS and mobile push, according to their preferences. About 20 million
> notifications a day, with OTPs that must arrive within 10 seconds.

Spend the first five minutes on the rate limiter: say the seven steps
above out loud to an imaginary interviewer, against a timer. Then use
fifteen minutes on the notification service:

1. **Requirements and numbers (4 min):** channels, priorities, latency per
   priority, delivery guarantee, 20M/day → average and peak per second,
   per channel.
2. **Architecture (7 min):** from event to provider and back (delivery
   receipts). Where are the queues? Where are preferences checked? Where
   is deduplication?
3. **Deep dives (4 min):** pick two: OTP latency under a marketing blast.
   A provider outage. The dedupe key and where it's stored. Fan-out to
   100,000 recipients.

??? tip "Stuck? Hints, one at a time"
    1. Where does an OTP wait while 2 million marketing emails are queued?
    2. The SMS provider's API timed out. Did the text go out?
    3. A merchant turned off emails a minute ago, and 10,000 of their
       notifications are already queued. What happens?

---

## S3 · Finish and explain {#s3-finish-and-explain}

20 minutes.

Present the notification service in five minutes, out loud, then open the model answers. Did your rate-limiter warm-up hit all seven steps?

> Design a notification service that sends email, SMS and push for a
> payments company, with OTPs delivered within ten seconds.

??? note "Model answer: the notification service"
    <div class="illo" data-illo="notify"></div>

    **Requirements.** Channels: email, SMS, push. Priorities: critical
    (OTP, security alerts: p99 under 10s), transactional (payment
    receipts: under a minute), bulk (digests, announcements: within
    hours). At-least-once delivery with deduplication. Preferences and
    quiet hours honoured. Delivery status queryable.

    **Numbers.** 20M/day ≈ 230/s average, perhaps 2,000/s at peak, most of
    it email. OTPs are a small share but the strictest. Provider limits,
    not our servers, are the binding constraint: ask for them.

    **Architecture.**

    1. **Ingest:** services publish events to Kafka (through their outbox,
       so events aren't lost). The **notification router** consumes them,
       looks up recipients and templates, and writes one **notification
       record** per recipient and channel with a dedupe key
       (`event_id:channel:recipient`) under a unique constraint.
    2. **Queues per channel and priority:** `sms.critical`,
       `email.transactional`, `email.bulk`, and so on. Critical queues have
       dedicated workers that bulk traffic can never occupy.
    3. **Channel workers** check preferences and quiet hours at send time,
       render the template, call the provider with the dedupe key as the
       provider's idempotency key where supported, and record the outcome.
    4. **Per-provider protection:** a token bucket matching the provider's
       limit, retries with backoff and jitter, a circuit breaker, and a
       **failover provider** for critical SMS (two SMS vendors is normal).
    5. **Delivery receipts** come back by provider webhooks and update the
       notification record. A status API reads it.
    6. **Fan-out jobs** for broadcasts: one job expands recipients in
       batches of a thousand into the bulk queue, resumable from a cursor.

    **Deep dive: OTPs under a marketing blast.** Separate queue, separate
    workers, separate provider rate budget reserved for critical traffic.
    A bulk backlog of millions then costs OTPs nothing.

    **Deep dive: a provider times out.** The message may have gone. Retry
    with the same idempotency key if the provider supports one. Otherwise
    accept a small duplicate rate for transactional messages, and for
    OTPs prefer a duplicate to a miss. Record attempts.

    **Failures.** Kafka down: producers' outboxes buffer. Router down:
    events wait in Kafka, lag alerts fire. A provider down: breaker opens,
    fail over for critical traffic, queue the rest. Database for records
    down: workers stop. A dedupe store you can't check means you can't
    send safely.

    **Trade-offs.** At-least-once with dedupe, not exactly-once. Preference
    checks at send time cost a lookup per message (cached with a short
    TTL) but respect changes. Per-channel queues mean more moving parts,
    bought for isolation.

??? note "Model answer: the rate limiter"
    See [Day 54's answer](day-54.md#s3-finish-and-explain). In short: a
    token bucket as GCRA, and one Redis Lua script per request with Redis's
    clock. Keys with TTL, and a 50ms timeout with a local-share fallback.
    429 with `Retry-After`, and keys sharded across Redis for scale.

## Wrap-up

Next: [Day 60 · System design: a distributed job queue and scheduler](day-60.md).
