BEGIN;
CREATE TABLE wallets (
 id text PRIMARY KEY CHECK (octet_length(id) BETWEEN 1 AND 128),
 opening_balance bigint NOT NULL CHECK (opening_balance >= 0),
 balance bigint NOT NULL CHECK (balance >= 0)
);

CREATE TABLE transfers (
 id uuid PRIMARY KEY,
 from_wallet_id text NOT NULL,
 to_wallet_id text NOT NULL,
 amount bigint NOT NULL CHECK (amount > 0),
 status text NOT NULL CHECK (status IN ('PENDING','PROCESSED','FAILED')),
 failure_code text,
 created_at timestamptz NOT NULL DEFAULT now(),
 CHECK (from_wallet_id <> to_wallet_id),
 CHECK ((status = 'FAILED') = (failure_code IS NOT NULL))
);
CREATE INDEX transfers_from_wallet ON transfers (from_wallet_id, created_at);
CREATE INDEX transfers_to_wallet ON transfers (to_wallet_id, created_at);

CREATE TABLE ledger_entries (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 transfer_id uuid NOT NULL REFERENCES transfers(id),
 wallet_id text NOT NULL REFERENCES wallets(id),
 type text NOT NULL CHECK (type IN ('DEBIT','CREDIT')),
 amount bigint NOT NULL CHECK (amount > 0),
 UNIQUE (transfer_id, type)
);
CREATE INDEX ledger_entries_wallet ON ledger_entries(wallet_id);

CREATE TABLE idempotency_records (
 key text PRIMARY KEY CHECK (octet_length(key) BETWEEN 1 AND 128),
 from_wallet_id text NOT NULL,
 to_wallet_id text NOT NULL,
 amount bigint NOT NULL CHECK (amount > 0),
 transfer_id uuid UNIQUE REFERENCES transfers(id),
 response_status integer CHECK (response_status IN (201,404,422)),
 response_body bytea,
 created_at timestamptz NOT NULL DEFAULT now()
);

-- Terminal records are historical facts; corrections require a new transfer.
CREATE FUNCTION guard_transfer() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_OP = 'DELETE' THEN
  RAISE EXCEPTION 'transfers cannot be deleted' USING ERRCODE = '23514';
 END IF;
 IF OLD.status <> 'PENDING' OR NEW.id <> OLD.id
    OR NEW.from_wallet_id <> OLD.from_wallet_id OR NEW.to_wallet_id <> OLD.to_wallet_id
    OR NEW.amount <> OLD.amount OR NEW.created_at <> OLD.created_at THEN
  RAISE EXCEPTION 'transfer is immutable except pending finalization' USING ERRCODE = '23514';
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER transfer_immutable BEFORE UPDATE OR DELETE ON transfers
 FOR EACH ROW EXECUTE FUNCTION guard_transfer();

CREATE FUNCTION guard_ledger() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 RAISE EXCEPTION 'ledger entries are immutable' USING ERRCODE = '23514';
END $$;
CREATE TRIGGER ledger_immutable BEFORE UPDATE OR DELETE ON ledger_entries
 FOR EACH ROW EXECUTE FUNCTION guard_ledger();

-- Check the final transaction state, not an intermediate one-entry state.
CREATE FUNCTION check_transfer_ledger() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
 transfer_key uuid;
 tr transfers%ROWTYPE;
 entry_count bigint;
 matching_count bigint;
BEGIN
 IF TG_TABLE_NAME = 'transfers' THEN transfer_key := NEW.id;
 ELSE transfer_key := NEW.transfer_id;
 END IF;
 SELECT * INTO STRICT tr FROM transfers WHERE id = transfer_key;
 SELECT count(*), count(*) FILTER (WHERE amount = tr.amount AND
   ((type = 'DEBIT' AND wallet_id = tr.from_wallet_id) OR
    (type = 'CREDIT' AND wallet_id = tr.to_wallet_id)))
 INTO entry_count, matching_count FROM ledger_entries WHERE transfer_id = transfer_key;
 IF tr.status = 'PENDING' OR
    (tr.status = 'PROCESSED' AND (entry_count <> 2 OR matching_count <> 2)) OR
    (tr.status = 'FAILED' AND entry_count <> 0) THEN
  RAISE EXCEPTION 'invalid terminal state or ledger for transfer %', transfer_key USING ERRCODE = '23514';
 END IF;
 RETURN NULL;
END $$;
CREATE CONSTRAINT TRIGGER transfer_ledger_complete AFTER INSERT OR UPDATE ON transfers
 DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION check_transfer_ledger();
CREATE CONSTRAINT TRIGGER ledger_transfer_complete AFTER INSERT ON ledger_entries
 DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION check_transfer_ledger();

CREATE FUNCTION guard_idempotency() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_OP = 'DELETE' THEN
  RAISE EXCEPTION 'idempotency records cannot be deleted' USING ERRCODE = '23514';
 END IF;
 IF OLD.transfer_id IS NOT NULL OR NEW.key <> OLD.key
    OR NEW.from_wallet_id <> OLD.from_wallet_id OR NEW.to_wallet_id <> OLD.to_wallet_id
    OR NEW.amount <> OLD.amount OR NEW.created_at <> OLD.created_at THEN
  RAISE EXCEPTION 'idempotency record is immutable except finalization' USING ERRCODE = '23514';
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER idempotency_immutable BEFORE UPDATE OR DELETE ON idempotency_records
 FOR EACH ROW EXECUTE FUNCTION guard_idempotency();

CREATE FUNCTION check_idempotency_complete() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE r idempotency_records%ROWTYPE;
BEGIN
 SELECT * INTO STRICT r FROM idempotency_records WHERE key = NEW.key;
 IF r.transfer_id IS NULL OR r.response_status IS NULL OR r.response_body IS NULL THEN
  RAISE EXCEPTION 'idempotency result must be complete' USING ERRCODE = '23514';
 END IF;
 IF NOT EXISTS (SELECT 1 FROM transfers t WHERE t.id = r.transfer_id
   AND t.from_wallet_id = r.from_wallet_id AND t.to_wallet_id = r.to_wallet_id AND t.amount = r.amount
   AND ((t.status = 'PROCESSED' AND r.response_status = 201)
     OR (t.status = 'FAILED' AND r.response_status IN (404,422)))) THEN
  RAISE EXCEPTION 'idempotency result must match transfer' USING ERRCODE = '23514';
 END IF;
 RETURN NULL;
END $$;
CREATE CONSTRAINT TRIGGER idempotency_complete AFTER INSERT OR UPDATE ON idempotency_records
 DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION check_idempotency_complete();
COMMIT;
