-- PENDING only exists inside the database transaction that creates a transfer: it
-- claims the idempotency key, and the same transaction moves it to PROCESSED or
-- FAILED. This check runs at COMMIT and rejects the commit if the transfer is still
-- PENDING, so no transfer can be saved half done.
--
-- It re-reads the row because NEW is the row as inserted, which is always PENDING.
CREATE FUNCTION transactions_check_not_pending() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF (SELECT status FROM transactions WHERE transaction_id = NEW.transaction_id) = 'PENDING' THEN
        RAISE EXCEPTION 'transfer % is still PENDING at commit: set it to PROCESSED or FAILED first', NEW.transaction_id
            USING ERRCODE = 'check_violation';
    END IF;
    RETURN NULL;
END $$;

CREATE CONSTRAINT TRIGGER transactions_check_not_pending
    AFTER INSERT ON transactions
    DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW EXECUTE FUNCTION transactions_check_not_pending();
