-- Amounts are stored as BIGINT minor units (INR paise), never FLOAT/REAL.
CREATE TABLE IF NOT EXISTS wallets (
    wallet_id   TEXT PRIMARY KEY,
    balance     BIGINT NOT NULL DEFAULT 0 CHECK (balance >= 0),
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS transfers (
    transfer_id      BIGSERIAL PRIMARY KEY,
    from_wallet_id   TEXT NOT NULL REFERENCES wallets(wallet_id),
    to_wallet_id     TEXT NOT NULL REFERENCES wallets(wallet_id),
    amount           BIGINT NOT NULL CHECK (amount > 0),
    status           TEXT NOT NULL CHECK (status IN ('PENDING', 'PROCESSED', 'FAILED')),
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CHECK (from_wallet_id <> to_wallet_id)
);

CREATE TABLE IF NOT EXISTS ledger_entries (
    entry_id      BIGSERIAL PRIMARY KEY,
    transfer_id   BIGINT NOT NULL REFERENCES transfers(transfer_id),
    wallet_id     TEXT NOT NULL REFERENCES wallets(wallet_id),
    entry_type    TEXT NOT NULL CHECK (entry_type IN ('DEBIT', 'CREDIT')),
    amount        BIGINT NOT NULL CHECK (amount > 0),
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (transfer_id, wallet_id),
    UNIQUE (transfer_id, entry_type)
);

CREATE INDEX IF NOT EXISTS idx_ledger_wallet_created
    ON ledger_entries(wallet_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_transfers_created
    ON transfers(created_at DESC);

-- A key and its final response are committed atomically with the transfer.
-- NULL response is only visible inside the transaction that claimed the key.
CREATE TABLE IF NOT EXISTS idempotency_records (
    idempotency_key TEXT PRIMARY KEY,
    request_hash    TEXT NOT NULL,
    response_json   JSONB,
    http_status     INTEGER,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CHECK (
        (response_json IS NULL AND http_status IS NULL)
        OR
        (response_json IS NOT NULL AND http_status IS NOT NULL)
    )
);

-- At commit, every processed transfer must have exactly one debit and one
-- credit of equal value. A deferred trigger checks the final transaction state.
CREATE OR REPLACE FUNCTION validate_processed_transfer_ledger()
RETURNS TRIGGER AS $$
DECLARE
    current_status TEXT;
    entry_count INTEGER;
    debit_total BIGINT;
    credit_total BIGINT;
BEGIN
    SELECT status INTO current_status
    FROM transfers WHERE transfer_id = NEW.transfer_id;

    IF current_status = 'PROCESSED' THEN
        SELECT COUNT(*),
               COALESCE(SUM(amount) FILTER (WHERE entry_type = 'DEBIT'), 0),
               COALESCE(SUM(amount) FILTER (WHERE entry_type = 'CREDIT'), 0)
        INTO entry_count, debit_total, credit_total
        FROM ledger_entries
        WHERE transfer_id = NEW.transfer_id;

        IF entry_count <> 2 OR debit_total <= 0 OR debit_total <> credit_total THEN
            RAISE EXCEPTION 'ledger does not balance for transfer %', NEW.transfer_id;
        END IF;
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS trg_validate_ledger_after_entry ON ledger_entries;
CREATE CONSTRAINT TRIGGER trg_validate_ledger_after_entry
AFTER INSERT ON ledger_entries
DEFERRABLE INITIALLY DEFERRED
FOR EACH ROW EXECUTE FUNCTION validate_processed_transfer_ledger();

-- Also validate when a transfer is marked PROCESSED, including the case where
-- an application bug updates the state but forgets to create ledger entries.
CREATE OR REPLACE FUNCTION validate_transfer_state_ledger()
RETURNS TRIGGER AS $$
DECLARE
    entry_count INTEGER;
    debit_total BIGINT;
    credit_total BIGINT;
BEGIN
    IF NEW.status = 'PROCESSED' THEN
        SELECT COUNT(*),
               COALESCE(SUM(amount) FILTER (WHERE entry_type = 'DEBIT'), 0),
               COALESCE(SUM(amount) FILTER (WHERE entry_type = 'CREDIT'), 0)
        INTO entry_count, debit_total, credit_total
        FROM ledger_entries
        WHERE transfer_id = NEW.transfer_id;

        IF entry_count <> 2 OR debit_total <= 0 OR debit_total <> credit_total THEN
            RAISE EXCEPTION 'processed transfer % must have a balanced two-entry ledger', NEW.transfer_id;
        END IF;
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS trg_validate_ledger_after_transfer ON transfers;
CREATE CONSTRAINT TRIGGER trg_validate_ledger_after_transfer
AFTER INSERT OR UPDATE ON transfers
DEFERRABLE INITIALLY DEFERRED
FOR EACH ROW EXECUTE FUNCTION validate_transfer_state_ledger();

-- Ledger rows are immutable: corrections should be represented by new,
-- compensating entries/transfers rather than editing financial history.
CREATE OR REPLACE FUNCTION prevent_ledger_mutation()
RETURNS TRIGGER AS $$
BEGIN
    RAISE EXCEPTION 'ledger entries are immutable';
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS trg_ledger_immutable ON ledger_entries;
CREATE TRIGGER trg_ledger_immutable
BEFORE UPDATE OR DELETE ON ledger_entries
FOR EACH ROW EXECUTE FUNCTION prevent_ledger_mutation();

-- Demo wallets. Safe to run more than once.
INSERT INTO wallets (wallet_id, balance) VALUES
    ('wallet_1', 100000),
    ('wallet_2', 50000),
    ('wallet_3', 25000)
ON CONFLICT (wallet_id) DO NOTHING;
