BEGIN;
-- Row triggers do not fire for TRUNCATE. Protect every financial table,
-- including CASCADE and multi-table truncation, before any rows are removed.
CREATE FUNCTION reject_financial_truncate() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 RAISE EXCEPTION 'financial history cannot be truncated' USING ERRCODE = '23514';
END $$;
CREATE TRIGGER wallets_no_truncate BEFORE TRUNCATE ON wallets
 FOR EACH STATEMENT EXECUTE FUNCTION reject_financial_truncate();
CREATE TRIGGER transfers_no_truncate BEFORE TRUNCATE ON transfers
 FOR EACH STATEMENT EXECUTE FUNCTION reject_financial_truncate();
CREATE TRIGGER ledger_no_truncate BEFORE TRUNCATE ON ledger_entries
 FOR EACH STATEMENT EXECUTE FUNCTION reject_financial_truncate();
CREATE TRIGGER idempotency_no_truncate BEFORE TRUNCATE ON idempotency_records
 FOR EACH STATEMENT EXECUTE FUNCTION reject_financial_truncate();
COMMIT;
