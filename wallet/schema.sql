-- PostgreSQL 13+ schema.
-- store.initialize applies this whole file once, in one transaction.
--
-- Identifiers use COLLATE "C", which sorts by bytes the same way on macOS and
-- glibc. A transfer locks its two wallets in that order (store.LOCK_WALLETS uses
-- ORDER BY id), so the lock order is the same on dev machines and in CI.
--
-- A PK or UNIQUE index serves every access on the transfer path:
--   claim / replay        transfers(request_key)      UNIQUE
--   lock + update wallets wallets(id)                 PK
--   posting checks        ledger_entries(transfer_id, kind)  PK
-- reconcile reads every row, so a sequential scan is the right plan there.

CREATE TABLE wallets (
    id TEXT COLLATE "C" PRIMARY KEY,
    balance BIGINT NOT NULL CHECK (balance >= 0),
    opening_balance BIGINT NOT NULL CHECK (opening_balance >= 0)
);

-- request_key UNIQUE is the idempotency record. It binds the key forever to
-- (source, destination, amount) and to one terminal outcome. source and
-- destination are not foreign keys, because a FAILED transfer may name a wallet
-- that does not exist and a retry must still recognize it.
CREATE TABLE transfers (
    id TEXT COLLATE "C" PRIMARY KEY DEFAULT gen_random_uuid()::text,
    request_key TEXT COLLATE "C" NOT NULL UNIQUE,
    source TEXT COLLATE "C" NOT NULL,
    destination TEXT COLLATE "C" NOT NULL CHECK (source <> destination),
    amount BIGINT NOT NULL CHECK (amount > 0),
    state TEXT NOT NULL CHECK (state IN ('PENDING', 'PROCESSED', 'FAILED')),
    reason TEXT,
    CHECK ((state = 'FAILED') = (reason IS NOT NULL))
);

-- PK (transfer_id, kind) caps every transfer at one DEBIT and one CREDIT.
CREATE TABLE ledger_entries (
    transfer_id TEXT COLLATE "C" NOT NULL REFERENCES transfers (id),
    kind TEXT NOT NULL CHECK (kind IN ('DEBIT', 'CREDIT')),
    wallet_id TEXT COLLATE "C" NOT NULL REFERENCES wallets (id),
    amount BIGINT NOT NULL CHECK (amount > 0),
    PRIMARY KEY (transfer_id, kind)
);

-- One predicate for the commit-time guard and the audit (store.reconcile).
-- A committed transfer is terminal with exactly its postings, or it is listed here.
CREATE VIEW invalid_terminal_transfers AS
SELECT t.id FROM transfers AS t WHERE
    t.state = 'PENDING'
    OR (t.state = 'FAILED' AND EXISTS (SELECT 1 FROM ledger_entries e WHERE e.transfer_id = t.id))
    OR (t.state = 'PROCESSED' AND (
        NOT EXISTS (SELECT 1 FROM ledger_entries e WHERE e.transfer_id = t.id
                    AND e.kind = 'DEBIT' AND e.wallet_id = t.source AND e.amount = t.amount)
        OR NOT EXISTS (SELECT 1 FROM ledger_entries e WHERE e.transfer_id = t.id
                       AND e.kind = 'CREDIT' AND e.wallet_id = t.destination AND e.amount = t.amount)
    ));

-- Guards that need no lookup share one function. ERRCODE 23000 makes psycopg
-- raise IntegrityError.
CREATE FUNCTION refuse() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION '% on % refused by %', TG_OP, TG_TABLE_NAME, TG_NAME
        USING ERRCODE = 'integrity_constraint_violation';
END $$;

-- Transfers start PENDING. INSERT ... ON CONFLICT DO UPDATE runs the UPDATE
-- triggers below.
CREATE TRIGGER start_pending BEFORE INSERT ON transfers FOR EACH ROW
    WHEN (NEW.state <> 'PENDING') EXECUTE FUNCTION refuse();

CREATE TRIGGER freeze_transfer BEFORE UPDATE ON transfers FOR EACH ROW
    WHEN (OLD.state <> 'PENDING' OR OLD.id <> NEW.id OR OLD.request_key <> NEW.request_key
          OR OLD.source <> NEW.source OR OLD.destination <> NEW.destination
          OR OLD.amount <> NEW.amount)
    EXECUTE FUNCTION refuse();

CREATE TRIGGER keep_transfer BEFORE DELETE ON transfers
    FOR EACH ROW EXECUTE FUNCTION refuse();
CREATE TRIGGER keep_posting BEFORE DELETE ON ledger_entries
    FOR EACH ROW EXECUTE FUNCTION refuse();
CREATE TRIGGER freeze_posting BEFORE UPDATE ON ledger_entries
    FOR EACH ROW EXECUTE FUNCTION refuse();

CREATE TRIGGER require_opening BEFORE INSERT ON wallets FOR EACH ROW
    WHEN (NEW.balance <> NEW.opening_balance) EXECUTE FUNCTION refuse();
CREATE TRIGGER freeze_opening BEFORE UPDATE ON wallets FOR EACH ROW
    WHEN (OLD.id <> NEW.id OR OLD.opening_balance <> NEW.opening_balance)
    EXECUTE FUNCTION refuse();
CREATE TRIGGER keep_wallet BEFORE DELETE ON wallets
    FOR EACH ROW EXECUTE FUNCTION refuse();

-- TRUNCATE skips row triggers, so these refuse it outright, like the delete
-- guards above.
CREATE TRIGGER keep_transfers BEFORE TRUNCATE ON transfers
    FOR EACH STATEMENT EXECUTE FUNCTION refuse();
CREATE TRIGGER keep_postings BEFORE TRUNCATE ON ledger_entries
    FOR EACH STATEMENT EXECUTE FUNCTION refuse();
CREATE TRIGGER keep_wallets BEFORE TRUNCATE ON wallets
    FOR EACH STATEMENT EXECUTE FUNCTION refuse();

-- This runs at COMMIT for every inserted or updated transfer. A PENDING transfer
-- never commits. PROCESSED needs exactly its source DEBIT and destination CREDIT
-- of amount, and FAILED needs zero postings. Because no other transaction can see
-- a PENDING row, the cross-row guards are safe at READ COMMITTED, and replay can
-- trust that every committed transfer is terminal. The function reads the row
-- through the view, because NEW is out of date for the INSERT event by commit time.
CREATE FUNCTION check_terminal() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF EXISTS (SELECT 1 FROM invalid_terminal_transfers WHERE id = NEW.id) THEN
        RAISE EXCEPTION 'transfer % must commit terminal with valid postings', NEW.id
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NULL;
END $$;
CREATE CONSTRAINT TRIGGER check_terminal AFTER INSERT OR UPDATE ON transfers
    DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW EXECUTE FUNCTION check_terminal();

CREATE FUNCTION post_pending() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF (SELECT state FROM transfers WHERE id = NEW.transfer_id) IS DISTINCT FROM 'PENDING' THEN
        RAISE EXCEPTION 'postings require a pending transfer'
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NEW;
END $$;
CREATE TRIGGER post_pending BEFORE INSERT ON ledger_entries
    FOR EACH ROW EXECUTE FUNCTION post_pending();
