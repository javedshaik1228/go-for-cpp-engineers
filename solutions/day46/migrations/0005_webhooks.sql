-- Webhook deliveries queued by the idempotent broker consumer. event_id is
-- unique so at-least-once redeliveries from the broker never enqueue twice.
-- Day 13's dispatcher claims pending rows with leases, signs payloads with
-- HMAC-SHA256, retries with backoff and dead-letters exhausted deliveries.

CREATE TABLE webhook_deliveries (
    id              text        PRIMARY KEY,
    event_id        text        NOT NULL UNIQUE,
    merchant_id     text        NOT NULL,
    event_type      text        NOT NULL,
    payload         jsonb       NOT NULL,
    status          text        NOT NULL DEFAULT 'pending',
    attempts        integer     NOT NULL DEFAULT 0,
    next_attempt_at timestamptz NOT NULL DEFAULT now(),
    lease_until     timestamptz,
    last_error      text        NOT NULL DEFAULT '',
    created_at      timestamptz NOT NULL DEFAULT now(),
    delivered_at    timestamptz
);

CREATE INDEX webhook_deliveries_due ON webhook_deliveries (next_attempt_at)
    WHERE status = 'pending';
