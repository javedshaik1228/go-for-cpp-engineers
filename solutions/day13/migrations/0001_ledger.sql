-- The double-entry ledger.
--
-- accounts.balance is a running total maintained by Post under a row lock.
-- It's derived data (the sum of the account's postings), kept so a balance
-- read and an overdraft check are one indexed row, not a scan.

CREATE TABLE accounts (
    id         text        PRIMARY KEY,
    type       smallint    NOT NULL CHECK (type BETWEEN 1 AND 5),
    currency   char(3)     NOT NULL,
    balance    bigint      NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE entries (
    id          text        PRIMARY KEY,
    description text        NOT NULL,
    created_at  timestamptz NOT NULL
);

CREATE TABLE postings (
    -- seq orders postings globally, so "newest first" is ORDER BY seq DESC.
    seq        bigint  GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    entry_id   text    NOT NULL REFERENCES entries (id),
    account_id text    NOT NULL REFERENCES accounts (id),
    amount     bigint  NOT NULL CHECK (amount <> 0),
    currency   char(3) NOT NULL
);

-- History(account, limit): equality on account_id, then seq descending.
-- The column order matters: (seq, account_id) couldn't serve this query.
CREATE INDEX postings_account_seq ON postings (account_id, seq DESC);

-- Foreign keys aren't indexed automatically in Postgres.
CREATE INDEX postings_entry ON postings (entry_id);
