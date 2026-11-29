-- +goose Up
-- Triggers that keep the ledger correct even if application code is wrong.
-- Errors use SQLSTATE 23000 (integrity_constraint_violation) so the
-- repository can tell them apart from transient failures.

-- 1. Ledger entries are append-only. Corrections are new entries.
-- +goose StatementBegin
CREATE FUNCTION ledger_entries_forbid_change() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'ledger_entries are append-only (% rejected)', TG_OP
        USING ERRCODE = '23000';
END;
$$;
-- +goose StatementEnd

CREATE TRIGGER ledger_entries_immutable
    BEFORE UPDATE OR DELETE ON ledger_entries
    FOR EACH ROW EXECUTE FUNCTION ledger_entries_forbid_change();

CREATE TRIGGER ledger_entries_no_truncate
    BEFORE TRUNCATE ON ledger_entries
    FOR EACH STATEMENT EXECUTE FUNCTION ledger_entries_forbid_change();

-- 2. Transfers: only PENDING -> PROCESSED | FAILED, once; identity fields never change;
--    transfers are never deleted.
-- +goose StatementBegin
CREATE FUNCTION transfers_guard() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'DELETE' THEN
        RAISE EXCEPTION 'transfers cannot be deleted' USING ERRCODE = '23000';
    END IF;

    IF NEW.id              IS DISTINCT FROM OLD.id
    OR NEW.idempotency_key IS DISTINCT FROM OLD.idempotency_key
    OR NEW.from_wallet_id  IS DISTINCT FROM OLD.from_wallet_id
    OR NEW.to_wallet_id    IS DISTINCT FROM OLD.to_wallet_id
    OR NEW.amount          IS DISTINCT FROM OLD.amount
    OR NEW.currency        IS DISTINCT FROM OLD.currency
    OR NEW.metadata        IS DISTINCT FROM OLD.metadata
    OR NEW.created_at      IS DISTINCT FROM OLD.created_at THEN
        RAISE EXCEPTION 'transfer % identity fields are immutable', OLD.id
            USING ERRCODE = '23000';
    END IF;

    -- Only a PENDING transfer may change; its new status is limited to the
    -- three valid values by the CHECK constraint.
    IF OLD.status <> 'PENDING' THEN
        RAISE EXCEPTION 'transfer % is % and can no longer change', OLD.id, OLD.status
            USING ERRCODE = '23000';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd

CREATE TRIGGER transfers_guard_update
    BEFORE UPDATE OR DELETE ON transfers
    FOR EACH ROW EXECUTE FUNCTION transfers_guard();

-- 3. Wallet identity never changes. Changing id or currency would also take
--    FOR UPDATE row locks and reintroduce the FK lock conflict (00-research §4.1).
-- +goose StatementBegin
CREATE FUNCTION wallets_guard() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.id IS DISTINCT FROM OLD.id
    OR NEW.kind IS DISTINCT FROM OLD.kind
    OR NEW.currency IS DISTINCT FROM OLD.currency
    OR NEW.created_at IS DISTINCT FROM OLD.created_at THEN
        RAISE EXCEPTION 'wallet % identity fields are immutable', OLD.id
            USING ERRCODE = '23000';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd

CREATE TRIGGER wallets_guard_update
    BEFORE UPDATE ON wallets
    FOR EACH ROW EXECUTE FUNCTION wallets_guard();

-- 4. At COMMIT every touched transfer must be finished and balanced:
--    PROCESSED -> exactly one DEBIT on from and one CREDIT on to, each of amount;
--    FAILED    -> no entries;
--    PENDING   -> not allowed to commit (the sync design never leaves one behind).
--    Deferred, so the rows of one transaction can be written in any order.
-- +goose StatementBegin
CREATE FUNCTION assert_transfer_balanced(p_transfer_id UUID) RETURNS void
LANGUAGE plpgsql AS $$
DECLARE
    t       transfers%ROWTYPE;
    n_legs  INT;
    n_debit INT;
    n_credit INT;
BEGIN
    SELECT * INTO t FROM transfers WHERE id = p_transfer_id;
    IF NOT FOUND THEN
        RETURN; -- the ledger FK reports orphan entries
    END IF;

    SELECT count(*),
           count(*) FILTER (WHERE direction = 'DEBIT'  AND wallet_id = t.from_wallet_id
                                AND amount = t.amount AND currency = t.currency),
           count(*) FILTER (WHERE direction = 'CREDIT' AND wallet_id = t.to_wallet_id
                                AND amount = t.amount AND currency = t.currency)
      INTO n_legs, n_debit, n_credit
      FROM ledger_entries
     WHERE transfer_id = p_transfer_id;

    IF t.status = 'PENDING' THEN
        RAISE EXCEPTION 'transfer % committed while PENDING', t.id USING ERRCODE = '23000';
    ELSIF t.status = 'FAILED' AND n_legs <> 0 THEN
        RAISE EXCEPTION 'FAILED transfer % has % ledger entries', t.id, n_legs USING ERRCODE = '23000';
    ELSIF t.status = 'PROCESSED' AND (n_legs <> 2 OR n_debit <> 1 OR n_credit <> 1) THEN
        RAISE EXCEPTION 'PROCESSED transfer % is unbalanced (legs=%, debit=%, credit=%)',
            t.id, n_legs, n_debit, n_credit USING ERRCODE = '23000';
    END IF;
END;
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION transfers_check_balanced() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    PERFORM assert_transfer_balanced(NEW.id);
    RETURN NULL;
END;
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION ledger_entries_check_balanced() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    PERFORM assert_transfer_balanced(NEW.transfer_id);
    RETURN NULL;
END;
$$;
-- +goose StatementEnd

CREATE CONSTRAINT TRIGGER transfers_ledger_balanced
    AFTER INSERT OR UPDATE ON transfers
    DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW EXECUTE FUNCTION transfers_check_balanced();

CREATE CONSTRAINT TRIGGER ledger_entries_ledger_balanced
    AFTER INSERT ON ledger_entries
    DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW EXECUTE FUNCTION ledger_entries_check_balanced();

-- +goose Down
DROP TRIGGER ledger_entries_ledger_balanced ON ledger_entries;
DROP TRIGGER transfers_ledger_balanced ON transfers;
DROP FUNCTION ledger_entries_check_balanced();
DROP FUNCTION transfers_check_balanced();
DROP FUNCTION assert_transfer_balanced(UUID);
DROP TRIGGER wallets_guard_update ON wallets;
DROP FUNCTION wallets_guard();
DROP TRIGGER transfers_guard_update ON transfers;
DROP FUNCTION transfers_guard();
DROP TRIGGER ledger_entries_no_truncate ON ledger_entries;
DROP TRIGGER ledger_entries_immutable ON ledger_entries;
DROP FUNCTION ledger_entries_forbid_change();
