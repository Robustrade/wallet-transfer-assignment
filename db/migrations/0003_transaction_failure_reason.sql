-- A FAILED transfer records why it failed, so a retry with the same idempotency key
-- gets the same error as the first request. The code is set in the same UPDATE that
-- moves the transfer from PENDING to FAILED, and only a FAILED transfer has one.
--
-- NOT VALID: transfers that failed before this column existed keep a NULL reason
-- (a retry of one gets a generic "transfer failed"). They are final, so they are
-- never updated; every new or updated row is checked.
ALTER TABLE transactions
    ADD COLUMN failure_reason varchar(40),
    ADD CONSTRAINT transactions_failure_reason_check CHECK (
        (status = 'FAILED') = (failure_reason IS NOT NULL)
        AND failure_reason IN ('ACCOUNT_NOT_ACTIVE', 'CURRENCY_MISMATCH', 'INSUFFICIENT_FUNDS')
    ) NOT VALID;

-- As in 0001, except that failure_reason may change along with status. It can still
-- only change while the transfer is PENDING: PROCESSED and FAILED stay final.
CREATE OR REPLACE FUNCTION transactions_guard() RETURNS trigger LANGUAGE plpgsql AS $$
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
    IF (to_jsonb(NEW) - 'status' - 'failure_reason') <> (to_jsonb(OLD) - 'status' - 'failure_reason') THEN
        RAISE EXCEPTION 'only the status and failure reason of transfer % can change', OLD.transaction_id
            USING ERRCODE = 'check_violation';
    END IF;
    RETURN NEW;
END $$;
