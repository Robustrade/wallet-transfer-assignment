CREATE FUNCTION ensure_idempotency_record_completed() RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
BEGIN
    IF EXISTS (
        SELECT 1
        FROM idempotency_records
        WHERE idempotency_key = NEW.idempotency_key
          AND completed_at IS NULL
    ) THEN
        RAISE EXCEPTION 'idempotency record must be completed before commit'
            USING ERRCODE = '23514';
    END IF;
    RETURN NULL;
END;
$$;
