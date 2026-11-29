-- +goose Up
-- Schema for wallet-to-wallet transfers. See docs/design/02-design.md §1.
-- Money is BIGINT minor units, enumerations are TEXT + CHECK, every FK is
-- ON DELETE RESTRICT.

CREATE TABLE wallets (
    id          TEXT        PRIMARY KEY CHECK (id ~ '^[A-Za-z0-9_-]{1,64}$'),
    kind        TEXT        NOT NULL DEFAULT 'USER' CHECK (kind IN ('USER', 'SYSTEM')),
    currency    CHAR(3)     NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    balance     BIGINT      NOT NULL DEFAULT 0,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now(),

    CONSTRAINT wallets_balance_non_negative CHECK (kind = 'SYSTEM' OR balance >= 0),
    CONSTRAINT wallets_id_currency_key      UNIQUE (id, currency)
) WITH (fillfactor = 80); -- room for HOT updates: balance changes constantly and is not indexed

-- At most one SYSTEM (funding) wallet per currency.
CREATE UNIQUE INDEX wallets_one_system_per_currency ON wallets (currency) WHERE kind = 'SYSTEM';

CREATE TABLE transfers (
    id               UUID        PRIMARY KEY DEFAULT gen_random_uuid(),
    idempotency_key  TEXT        NOT NULL UNIQUE,
    from_wallet_id   TEXT        NOT NULL,
    to_wallet_id     TEXT        NOT NULL,
    amount           BIGINT      NOT NULL CHECK (amount > 0),
    currency         CHAR(3)     NOT NULL,
    status           TEXT        NOT NULL DEFAULT 'PENDING'
                                 CHECK (status IN ('PENDING', 'PROCESSED', 'FAILED')),
    failure_reason   TEXT,
    metadata         JSONB       NOT NULL DEFAULT '{}'::jsonb,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now(),

    CONSTRAINT transfers_distinct_wallets CHECK (from_wallet_id <> to_wallet_id),
    CONSTRAINT transfers_failure_reason_iff_failed
        CHECK ((status = 'FAILED') = (failure_reason IS NOT NULL)),
    CONSTRAINT transfers_metadata_is_object CHECK (jsonb_typeof(metadata) = 'object'),
    CONSTRAINT transfers_metadata_size      CHECK (octet_length(metadata::text) <= 4096),
    -- Composite FKs: both wallets must hold the transfer's currency.
    CONSTRAINT transfers_from_fk FOREIGN KEY (from_wallet_id, currency)
        REFERENCES wallets (id, currency) ON DELETE RESTRICT,
    CONSTRAINT transfers_to_fk   FOREIGN KEY (to_wallet_id, currency)
        REFERENCES wallets (id, currency) ON DELETE RESTRICT
);
CREATE INDEX transfers_from_wallet_created_idx ON transfers (from_wallet_id, created_at, id);
CREATE INDEX transfers_to_wallet_created_idx   ON transfers (to_wallet_id,   created_at, id);

CREATE TABLE ledger_entries (
    id             BIGINT      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    transfer_id    UUID        NOT NULL REFERENCES transfers (id) ON DELETE RESTRICT,
    wallet_id      TEXT        NOT NULL,
    direction      TEXT        NOT NULL CHECK (direction IN ('DEBIT', 'CREDIT')),
    amount         BIGINT      NOT NULL CHECK (amount > 0),
    currency       CHAR(3)     NOT NULL,
    balance_after  BIGINT      NOT NULL,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),

    -- At most one debit and one credit per transfer.
    CONSTRAINT ledger_entries_one_leg_per_direction UNIQUE (transfer_id, direction),
    CONSTRAINT ledger_entries_wallet_fk FOREIGN KEY (wallet_id, currency)
        REFERENCES wallets (id, currency) ON DELETE RESTRICT
);
CREATE INDEX ledger_entries_wallet_created_idx ON ledger_entries (wallet_id, created_at, id);

CREATE TABLE idempotency_records (
    key              TEXT        PRIMARY KEY CHECK (char_length(key) BETWEEN 1 AND 255),
    request_hash     TEXT        NOT NULL CHECK (request_hash ~ '^[0-9a-f]{64}$'),
    -- NULL only inside the transaction that claims the key; filled before COMMIT.
    response_status  INT         CHECK (response_status BETWEEN 100 AND 599),
    response_body    JSONB,
    transfer_id      UUID        UNIQUE REFERENCES transfers (id) ON DELETE RESTRICT,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE idempotency_records;
DROP TABLE ledger_entries;
DROP TABLE transfers;
DROP TABLE wallets;
