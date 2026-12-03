CREATE TABLE IF NOT EXISTS wallets (
    id          text PRIMARY KEY,
    balance     bigint NOT NULL CHECK (balance >= 0),
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS transfers (
    id                text PRIMARY KEY,
    idempotency_key   text NOT NULL UNIQUE,
    from_wallet_id    text NOT NULL,
    to_wallet_id      text NOT NULL,
    amount            bigint NOT NULL CHECK (amount > 0),
    status            text NOT NULL CHECK (status IN ('PENDING', 'PROCESSED', 'FAILED')),
    failure_code      text,
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now(),
    CHECK (
        (status = 'FAILED' AND failure_code IS NOT NULL)
        OR (status <> 'FAILED' AND failure_code IS NULL)
    )
);

CREATE INDEX IF NOT EXISTS transfers_from_wallet_idx
    ON transfers (from_wallet_id, created_at DESC);
CREATE INDEX IF NOT EXISTS transfers_to_wallet_idx
    ON transfers (to_wallet_id, created_at DESC);

CREATE TABLE IF NOT EXISTS ledger_entries (
    id            text PRIMARY KEY,
    wallet_id     text NOT NULL REFERENCES wallets(id),
    transfer_id   text NOT NULL REFERENCES transfers(id) ON DELETE RESTRICT,
    entry_type    text NOT NULL CHECK (entry_type IN ('DEBIT', 'CREDIT')),
    amount        bigint NOT NULL CHECK (amount > 0),
    created_at    timestamptz NOT NULL DEFAULT now(),
    UNIQUE (transfer_id, entry_type)
);

CREATE INDEX IF NOT EXISTS ledger_entries_wallet_idx
    ON ledger_entries (wallet_id, created_at DESC);

CREATE TABLE IF NOT EXISTS idempotency_records (
    idempotency_key  text PRIMARY KEY,
    request_hash     text NOT NULL,
    response_status  integer,
    response_body    jsonb,
    created_at       timestamptz NOT NULL DEFAULT now(),
    completed_at     timestamptz,
    CHECK (
        (response_status IS NULL AND response_body IS NULL AND completed_at IS NULL)
        OR
        (response_status IS NOT NULL AND response_body IS NOT NULL AND completed_at IS NOT NULL)
    )
);
