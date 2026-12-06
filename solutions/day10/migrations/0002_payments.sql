-- Payments. Status is stored as its name, not its Go iota value: reordering
-- the Go constants must never change what a stored row means.

CREATE TABLE payments (
    id             text        PRIMARY KEY,
    merchant_id    text        NOT NULL,
    amount         bigint      NOT NULL CHECK (amount > 0),
    currency       char(3)     NOT NULL,
    captured       bigint      NOT NULL DEFAULT 0,
    refunded       bigint      NOT NULL DEFAULT 0,
    status         text        NOT NULL,
    source         text        NOT NULL DEFAULT '',
    acquirer       text        NOT NULL DEFAULT '',
    acquirer_ref   text        NOT NULL DEFAULT '',
    risk_score     integer     NOT NULL DEFAULT 0,
    failure_reason text        NOT NULL DEFAULT '',
    version        bigint      NOT NULL,
    created_at     timestamptz NOT NULL,
    updated_at     timestamptz NOT NULL,
    CHECK (refunded <= captured AND captured <= amount)
);

-- A merchant's payments, newest first (dashboards, reconciliation).
CREATE INDEX payments_merchant_created ON payments (merchant_id, created_at DESC);
