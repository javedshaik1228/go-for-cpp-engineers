-- Idempotency keys and recovery points for crash-safe retries.
--
-- Primary key is (merchant_id, key), so keys are scoped per merchant.
-- response_status > 0 marks a completed request whose response is replayed
-- verbatim; while incomplete, recovery_point, payment_id and acquirer
-- record where a crashed or timed-out attempt got to so a retry resumes
-- instead of creating a second payment or calling a second bank.

CREATE TABLE idempotency_keys (
    merchant_id       text        NOT NULL,
    key               text        NOT NULL,
    fingerprint       bytea       NOT NULL,
    recovery_point    text        NOT NULL DEFAULT 'started',
    payment_id        text        NOT NULL DEFAULT '',
    acquirer          text        NOT NULL DEFAULT '',
    response_status   integer     NOT NULL DEFAULT 0,
    response_location text        NOT NULL DEFAULT '',
    response_body     bytea,
    in_flight         boolean     NOT NULL DEFAULT true,
    locked_at         timestamptz NOT NULL,
    created_at        timestamptz NOT NULL,
    updated_at        timestamptz NOT NULL,
    PRIMARY KEY (merchant_id, key)
);

CREATE INDEX idempotency_keys_created ON idempotency_keys (created_at);
