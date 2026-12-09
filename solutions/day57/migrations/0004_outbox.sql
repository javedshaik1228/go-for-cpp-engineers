-- Transactional outbox. Rows are written in the same Postgres transaction as
-- the payment state change and ledger postings, then polled by the relay with
-- SELECT ... FOR UPDATE SKIP LOCKED.

CREATE TABLE outbox (
    seq           bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    id            text        NOT NULL UNIQUE,
    topic         text        NOT NULL,
    partition_key text        NOT NULL,
    event_type    text        NOT NULL,
    payload       jsonb       NOT NULL,
    created_at    timestamptz NOT NULL DEFAULT now(),
    published_at  timestamptz
);

-- Partial index keeps only unpublished rows, so poll latency stays small even
-- when millions of historical rows have already been published.
CREATE INDEX outbox_unpublished ON outbox (seq) WHERE published_at IS NULL;
