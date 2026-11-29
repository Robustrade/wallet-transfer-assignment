-- A stored idempotency outcome is what every retry of that key gets back,
-- byte for byte, so once written it must never change. Nothing enforced
-- that: a completed record could be updated, deleted or truncated, so a
-- retry could return different bytes, or a key whose outcome was stored
-- without a transfer (a currency mismatch) could be claimed again.
--
-- The lifecycle the service uses is: INSERT the claim (no response yet),
-- then one UPDATE in the same transaction that completes it (00006 refuses
-- to commit an incomplete one). This guard allows exactly that:
--   * key, request_hash and created_at never change;
--   * a completed record (any response field set) never changes again;
--   * records are never deleted or truncated.
--
-- Keys are kept forever (README, "Assumptions"). A future retention job
-- would delete expired keys through a migration that replaces this guard,
-- not through ordinary writes.

-- +goose Up
-- +goose StatementBegin
CREATE FUNCTION idempotency_records_guard() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP IN ('DELETE', 'TRUNCATE') THEN
        RAISE EXCEPTION 'idempotency records cannot be deleted: retries rely on the stored outcome'
            USING ERRCODE = '23000';
    END IF;

    IF NEW.key IS DISTINCT FROM OLD.key
    OR NEW.request_hash IS DISTINCT FROM OLD.request_hash
    OR NEW.created_at IS DISTINCT FROM OLD.created_at THEN
        RAISE EXCEPTION 'idempotency record % key, request hash and created_at are immutable', OLD.key
            USING ERRCODE = '23000';
    END IF;

    IF OLD.response_status IS NOT NULL
    OR OLD.response_body IS NOT NULL
    OR OLD.transfer_id IS NOT NULL THEN
        RAISE EXCEPTION 'idempotency record % is already completed and cannot change', OLD.key
            USING ERRCODE = '23000';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd

CREATE TRIGGER idempotency_records_guard_change
    BEFORE UPDATE OR DELETE ON idempotency_records
    FOR EACH ROW EXECUTE FUNCTION idempotency_records_guard();

CREATE TRIGGER idempotency_records_no_truncate
    BEFORE TRUNCATE ON idempotency_records
    FOR EACH STATEMENT EXECUTE FUNCTION idempotency_records_guard();

-- +goose Down
DROP TRIGGER idempotency_records_no_truncate ON idempotency_records;
DROP TRIGGER idempotency_records_guard_change ON idempotency_records;
DROP FUNCTION idempotency_records_guard();
