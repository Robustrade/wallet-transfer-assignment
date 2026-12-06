-- Initial schema. Applied once by `make migrate`; tests load every file in db/migrations (see internal/testdb).

CREATE TABLE customers (
    customer_id uuid         NOT NULL PRIMARY KEY,
    name        varchar(100) NOT NULL,
    email       varchar(255) UNIQUE,
    phone       varchar(20)  UNIQUE,
    created_at  timestamptz  NOT NULL DEFAULT now()
);

CREATE TABLE customer_bank_accounts (
    bank_account_id      uuid         NOT NULL PRIMARY KEY,
    customer_id          uuid         NOT NULL REFERENCES customers (customer_id),
    bank_name            varchar(100) NOT NULL,
    account_number_last4 char(4)      NOT NULL,
    created_at           timestamptz  NOT NULL DEFAULT now()
);

CREATE TABLE accounts (
    account_id  uuid        NOT NULL PRIMARY KEY,
    customer_id uuid        NOT NULL REFERENCES customers (customer_id),
    balance     bigint      NOT NULL DEFAULT 0 CHECK (balance >= 0),
    currency    char(3)     NOT NULL,
    status      varchar(20) NOT NULL DEFAULT 'ACTIVE',
    created_at  timestamptz NOT NULL DEFAULT now(),
    UNIQUE (customer_id, currency),
    UNIQUE (account_id, currency) -- target of transactions' (source_account_id, currency) key
);

CREATE TABLE transactions (
    transaction_id         uuid         NOT NULL PRIMARY KEY,
    source_account_id      uuid         NOT NULL,
    destination_account_id uuid         NOT NULL REFERENCES accounts (account_id),
    amount                 bigint       NOT NULL CHECK (amount > 0),
    currency               char(3)      NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    status                 varchar(20)  NOT NULL DEFAULT 'PENDING' CHECK (status IN ('PENDING', 'PROCESSED', 'FAILED')),
    idempotency_key        varchar(255) NOT NULL UNIQUE CHECK (btrim(idempotency_key) <> ''),
    created_at             timestamptz  NOT NULL DEFAULT now(),
    CHECK (source_account_id <> destination_account_id),
    -- A transfer is in the source wallet's currency. The destination is not keyed the
    -- same way: a currency mismatch is recorded as FAILED. A PROCESSED transfer's
    -- CREDIT entry must match it (see transactions_check_ledger).
    FOREIGN KEY (source_account_id, currency) REFERENCES accounts (account_id, currency)
);

-- A transfer is created PENDING and moves once, to PROCESSED or FAILED, which are
-- final. Only its status can change, and a transfer is never deleted.
CREATE FUNCTION transactions_guard() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'DELETE' THEN
        RAISE EXCEPTION 'transfer % cannot be deleted', OLD.transaction_id
            USING ERRCODE = 'restrict_violation';
    END IF;
    IF TG_OP = 'INSERT' THEN
        IF NEW.status <> 'PENDING' THEN
            RAISE EXCEPTION 'transfer % must be created PENDING, not %', NEW.transaction_id, NEW.status
                USING ERRCODE = 'check_violation';
        END IF;
        RETURN NEW;
    END IF;
    IF OLD.status <> 'PENDING' THEN
        RAISE EXCEPTION 'transfer % is % and cannot change', OLD.transaction_id, OLD.status
            USING ERRCODE = 'check_violation';
    END IF;
    IF (to_jsonb(NEW) - 'status') <> (to_jsonb(OLD) - 'status') THEN
        RAISE EXCEPTION 'only the status of transfer % can change', OLD.transaction_id
            USING ERRCODE = 'check_violation';
    END IF;
    RETURN NEW;
END $$;

CREATE TRIGGER transactions_guard
    BEFORE INSERT OR UPDATE OR DELETE ON transactions
    FOR EACH ROW EXECUTE FUNCTION transactions_guard();

-- Checked at commit, once the transfer's ledger rows are written. A PROCESSED
-- transfer has exactly two entries: a DEBIT of the source and a CREDIT of the
-- destination, both for its amount and currency. A FAILED transfer has no ledger.
CREATE FUNCTION transactions_check_ledger() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.status = 'FAILED' AND EXISTS (
        SELECT 1 FROM ledger_transactions WHERE transaction_id = NEW.transaction_id
    ) THEN
        RAISE EXCEPTION 'FAILED transfer % has ledger entries', NEW.transaction_id
            USING ERRCODE = 'check_violation';
    END IF;
    IF NEW.status = 'PROCESSED' AND (
        SELECT count(*) = 2
           AND count(*) FILTER (WHERE e.entry_type = 'DEBIT'  AND e.account_id = NEW.source_account_id) = 1
           AND count(*) FILTER (WHERE e.entry_type = 'CREDIT' AND e.account_id = NEW.destination_account_id) = 1
           AND bool_and(e.amount = NEW.amount AND e.currency = NEW.currency)
          FROM ledger_transactions lt
          JOIN ledger_entries e USING (ledger_transaction_id)
         WHERE lt.transaction_id = NEW.transaction_id
    ) IS NOT TRUE THEN
        RAISE EXCEPTION 'PROCESSED transfer % does not have one matching DEBIT and one matching CREDIT', NEW.transaction_id
            USING ERRCODE = 'check_violation';
    END IF;
    RETURN NULL;
END $$;

CREATE CONSTRAINT TRIGGER transactions_check_ledger
    AFTER UPDATE OF status ON transactions
    DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW WHEN (NEW.status <> 'PENDING')
    EXECUTE FUNCTION transactions_check_ledger();

CREATE TABLE ledger_transactions (
    ledger_transaction_id uuid        NOT NULL PRIMARY KEY,
    transaction_id        uuid        NOT NULL UNIQUE REFERENCES transactions (transaction_id),
    created_at            timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE ledger_entries (
    ledger_entry_id       uuid        NOT NULL PRIMARY KEY,
    ledger_transaction_id uuid        NOT NULL REFERENCES ledger_transactions (ledger_transaction_id),
    account_id            uuid        NOT NULL REFERENCES accounts (account_id),
    entry_type            varchar(10) NOT NULL CHECK (entry_type IN ('DEBIT', 'CREDIT')),
    amount                bigint      NOT NULL CHECK (amount > 0),
    currency              char(3)     NOT NULL,
    created_at            timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX ledger_entries_ledger_transaction_id_idx ON ledger_entries (ledger_transaction_id);

CREATE TABLE idempotency_keys (
    idempotency_id  uuid         NOT NULL PRIMARY KEY,
    customer_id     uuid         NOT NULL REFERENCES customers (customer_id),
    idempotency_key varchar(255) NOT NULL,
    request_hash    varchar(64)  NOT NULL,
    transaction_id  uuid REFERENCES transactions (transaction_id),
    response_status integer,
    response_body   jsonb,
    created_at      timestamptz  NOT NULL DEFAULT now(),
    UNIQUE (customer_id, idempotency_key)
);
