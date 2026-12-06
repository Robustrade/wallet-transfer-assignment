-- The ledger is written only by the database transaction that creates its transfer,
-- while that transfer is still PENDING (0002: it never commits PENDING). Once the
-- transfer has committed, its ledger is history: ledger rows can never be changed or
-- deleted, and no row can be added for a PROCESSED or FAILED transfer. Without this,
-- transactions_check_ledger (0001) checks a transfer's entries only when its status
-- changes, and anything written later would go unchecked.
CREATE FUNCTION ledger_guard() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    transfer_status text;
BEGIN
    IF TG_OP <> 'INSERT' THEN
        RAISE EXCEPTION '% rows cannot be changed or deleted', TG_TABLE_NAME
            USING ERRCODE = 'restrict_violation';
    END IF;

    IF TG_TABLE_NAME = 'ledger_transactions' THEN
        SELECT status INTO transfer_status
          FROM transactions
         WHERE transaction_id = NEW.transaction_id;
    ELSE
        SELECT t.status INTO transfer_status
          FROM ledger_transactions lt
          JOIN transactions t USING (transaction_id)
         WHERE lt.ledger_transaction_id = NEW.ledger_transaction_id;
    END IF;

    -- No transfer found: the foreign key rejects the row with its own error.
    IF transfer_status <> 'PENDING' THEN
        RAISE EXCEPTION 'transfer is % and its ledger cannot change', transfer_status
            USING ERRCODE = 'restrict_violation';
    END IF;
    RETURN NEW;
END $$;

CREATE TRIGGER ledger_transactions_guard
    BEFORE INSERT OR UPDATE OR DELETE ON ledger_transactions
    FOR EACH ROW EXECUTE FUNCTION ledger_guard();

CREATE TRIGGER ledger_entries_guard
    BEFORE INSERT OR UPDATE OR DELETE ON ledger_entries
    FOR EACH ROW EXECUTE FUNCTION ledger_guard();
