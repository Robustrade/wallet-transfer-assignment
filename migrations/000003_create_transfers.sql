CREATE TABLE transfers (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    idempotency_key TEXT NOT NULL UNIQUE
        REFERENCES idempotency_records (idempotency_key) ON DELETE RESTRICT,
    from_wallet_id TEXT NOT NULL
        REFERENCES wallets (id) ON DELETE RESTRICT,
    to_wallet_id TEXT NOT NULL
        REFERENCES wallets (id) ON DELETE RESTRICT,
    amount BIGINT NOT NULL CHECK (amount > 0),
    status TEXT NOT NULL DEFAULT 'PENDING'
        CHECK (status IN ('PENDING', 'PROCESSED', 'FAILED')),
    failure_reason TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT transfers_distinct_wallets_check CHECK (from_wallet_id <> to_wallet_id),
    CONSTRAINT transfers_failure_reason_check CHECK (
        (status = 'FAILED' AND failure_reason IS NOT NULL AND length(btrim(failure_reason)) > 0)
        OR
        (status <> 'FAILED' AND failure_reason IS NULL)
    )
);
