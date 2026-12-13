-- Wallets: holds current balance per wallet
CREATE TABLE wallets (
    id         VARCHAR(50) PRIMARY KEY,
    balance    BIGINT      NOT NULL DEFAULT 0,
    created_at TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT NOW(),

    CONSTRAINT chk_balance_non_negative CHECK (balance >= 0)
);

-- Transfers: records every transfer attempt with its outcome
-- No FK to wallets — allows recording failed transfers for non-existent wallets
CREATE TABLE transfers (
    id              UUID        PRIMARY KEY DEFAULT gen_random_uuid(),
    idempotency_key VARCHAR(255) NOT NULL,
    from_wallet_id  VARCHAR(50)  NOT NULL,
    to_wallet_id    VARCHAR(50)  NOT NULL,
    amount          BIGINT       NOT NULL,
    status          VARCHAR(20)  NOT NULL DEFAULT 'PENDING',
    failure_reason  TEXT,
    created_at      TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT NOW(),

    CONSTRAINT uq_idempotency_key   UNIQUE (idempotency_key),
    CONSTRAINT chk_amount_positive  CHECK (amount > 0),
    CONSTRAINT chk_different_wallets CHECK (from_wallet_id != to_wallet_id),
    CONSTRAINT chk_valid_status     CHECK (status IN ('PENDING', 'PROCESSED', 'FAILED'))
);

-- Ledger entries: double-entry bookkeeping — exactly two entries per successful transfer
CREATE TABLE ledger_entries (
    id          UUID        PRIMARY KEY DEFAULT gen_random_uuid(),
    wallet_id   VARCHAR(50) NOT NULL REFERENCES wallets(id),
    transfer_id UUID        NOT NULL REFERENCES transfers(id),
    type        VARCHAR(10) NOT NULL,
    amount      BIGINT      NOT NULL,
    created_at  TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT NOW(),

    CONSTRAINT chk_entry_type           CHECK (type IN ('DEBIT', 'CREDIT')),
    CONSTRAINT chk_entry_amount_positive CHECK (amount > 0),
    CONSTRAINT uq_transfer_type         UNIQUE (transfer_id, type)
);

-- Indexes for common query patterns
CREATE INDEX idx_transfers_idempotency_key ON transfers (idempotency_key);
CREATE INDEX idx_ledger_entries_transfer_id ON ledger_entries (transfer_id);
CREATE INDEX idx_ledger_entries_wallet_id   ON ledger_entries (wallet_id);
