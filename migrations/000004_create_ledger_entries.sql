CREATE TABLE ledger_entries (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    transfer_id UUID NOT NULL
        REFERENCES transfers (id) ON DELETE RESTRICT,
    wallet_id TEXT NOT NULL
        REFERENCES wallets (id) ON DELETE RESTRICT,
    entry_type TEXT NOT NULL CHECK (entry_type IN ('DEBIT', 'CREDIT')),
    amount BIGINT NOT NULL CHECK (amount > 0),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT ledger_entries_transfer_type_unique UNIQUE (transfer_id, entry_type)
);
