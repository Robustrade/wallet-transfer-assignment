-- A transfer that would take the destination balance past the largest bigint is
-- recorded as FAILED with reason BALANCE_LIMIT_EXCEEDED, like any other business-rule
-- failure, so a retry with the same key gets the same error. This replaces the
-- check from 0003 with one that also allows the new code.
--
-- NOT VALID, as in 0003: transfers that failed before 0003 keep a NULL reason.
ALTER TABLE transactions
    DROP CONSTRAINT transactions_failure_reason_check,
    ADD CONSTRAINT transactions_failure_reason_check CHECK (
        (status = 'FAILED') = (failure_reason IS NOT NULL)
        AND failure_reason IN ('ACCOUNT_NOT_ACTIVE', 'BALANCE_LIMIT_EXCEEDED', 'CURRENCY_MISMATCH', 'INSUFFICIENT_FUNDS')
    ) NOT VALID;
