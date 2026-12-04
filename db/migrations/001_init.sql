CREATE TABLE IF NOT EXISTS wallets (
    id          text PRIMARY KEY CHECK (octet_length(id) BETWEEN 1 AND 128),
    balance     bigint NOT NULL CHECK (balance >= 0),
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS transfers (
    id                text PRIMARY KEY CHECK (octet_length(id) BETWEEN 1 AND 64),
    idempotency_key   text NOT NULL UNIQUE
                          CHECK (octet_length(idempotency_key) BETWEEN 1 AND 255),
    from_wallet_id    text NOT NULL
                          CHECK (octet_length(from_wallet_id) BETWEEN 1 AND 128),
    to_wallet_id      text NOT NULL
                          CHECK (octet_length(to_wallet_id) BETWEEN 1 AND 128),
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
    id            text PRIMARY KEY CHECK (octet_length(id) BETWEEN 1 AND 64),
    wallet_id     text NOT NULL REFERENCES wallets(id)
                       CHECK (octet_length(wallet_id) BETWEEN 1 AND 128),
    transfer_id   text NOT NULL REFERENCES transfers(id) ON DELETE RESTRICT
                       CHECK (octet_length(transfer_id) BETWEEN 1 AND 64),
    entry_type    text NOT NULL CHECK (entry_type IN ('DEBIT', 'CREDIT')),
    amount        bigint NOT NULL CHECK (amount > 0),
    created_at    timestamptz NOT NULL DEFAULT now(),
    UNIQUE (transfer_id, entry_type)
);

CREATE INDEX IF NOT EXISTS ledger_entries_wallet_idx
    ON ledger_entries (wallet_id, created_at DESC);

CREATE OR REPLACE FUNCTION reject_ledger_mutation()
RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
    RAISE EXCEPTION 'ledger entries are append-only'
        USING ERRCODE = '55000';
END;
$$;

DROP TRIGGER IF EXISTS ledger_entries_immutable ON ledger_entries;
CREATE TRIGGER ledger_entries_immutable
BEFORE UPDATE OR DELETE ON ledger_entries
FOR EACH ROW
EXECUTE FUNCTION reject_ledger_mutation();

CREATE OR REPLACE FUNCTION enforce_transfer_ledger_balance()
RETURNS trigger
LANGUAGE plpgsql
AS $$
DECLARE
    checked_transfer_id text;
    transfer_status text;
    source_wallet text;
    destination_wallet text;
    transfer_amount bigint;
    total_entries integer;
    matching_debits integer;
    matching_credits integer;
BEGIN
    IF TG_TABLE_NAME = 'transfers' THEN
        checked_transfer_id := COALESCE(NEW.id, OLD.id);
    ELSE
        checked_transfer_id := COALESCE(NEW.transfer_id, OLD.transfer_id);
    END IF;

    SELECT status, from_wallet_id, to_wallet_id, amount
    INTO transfer_status, source_wallet, destination_wallet, transfer_amount
    FROM transfers
    WHERE id = checked_transfer_id;

    IF NOT FOUND THEN
        RETURN NULL;
    END IF;

    SELECT
        count(*),
        count(*) FILTER (
            WHERE entry_type = 'DEBIT'
              AND wallet_id = source_wallet
              AND amount = transfer_amount
        ),
        count(*) FILTER (
            WHERE entry_type = 'CREDIT'
              AND wallet_id = destination_wallet
              AND amount = transfer_amount
        )
    INTO total_entries, matching_debits, matching_credits
    FROM ledger_entries
    WHERE transfer_id = checked_transfer_id;

    IF transfer_status = 'PROCESSED' THEN
        IF total_entries <> 2 OR matching_debits <> 1 OR matching_credits <> 1 THEN
            RAISE EXCEPTION
                'processed transfer % must have one matching debit and credit',
                checked_transfer_id
                USING ERRCODE = '23514';
        END IF;
    ELSIF total_entries <> 0 THEN
        RAISE EXCEPTION
            'non-processed transfer % cannot have ledger entries',
            checked_transfer_id
            USING ERRCODE = '23514';
    END IF;

    RETURN NULL;
END;
$$;

DROP TRIGGER IF EXISTS transfers_ledger_balance ON transfers;
CREATE CONSTRAINT TRIGGER transfers_ledger_balance
AFTER INSERT OR UPDATE ON transfers
DEFERRABLE INITIALLY DEFERRED
FOR EACH ROW
EXECUTE FUNCTION enforce_transfer_ledger_balance();

DROP TRIGGER IF EXISTS ledger_entries_balance ON ledger_entries;
CREATE CONSTRAINT TRIGGER ledger_entries_balance
AFTER INSERT ON ledger_entries
DEFERRABLE INITIALLY DEFERRED
FOR EACH ROW
EXECUTE FUNCTION enforce_transfer_ledger_balance();

CREATE TABLE IF NOT EXISTS idempotency_records (
    idempotency_key  text PRIMARY KEY
                         CHECK (octet_length(idempotency_key) BETWEEN 1 AND 255),
    request_hash     text NOT NULL CHECK (octet_length(request_hash) = 64),
    response_status  integer,
    response_body    bytea,
    created_at       timestamptz NOT NULL DEFAULT now(),
    completed_at     timestamptz,
    CHECK (
        (response_status IS NULL AND response_body IS NULL AND completed_at IS NULL)
        OR
        (response_status IS NOT NULL AND response_body IS NOT NULL AND completed_at IS NOT NULL)
    )
);
