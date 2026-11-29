-- A transfer claims its idempotency key with an INSERT that has no response
-- yet, and fills in the response before COMMIT. Nothing in the schema
-- required the second step: a code path that committed after the claim
-- but before completing it would leave the key with no stored response,
-- and every later retry of that key would fail with a 500 for good.
--
-- A deferred check now refuses to commit an idempotency record without
-- its response status and body. Inside the transaction the claim may stay
-- incomplete, as before.

-- +goose Up
-- +goose StatementBegin
CREATE FUNCTION idempotency_records_check_completed() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    -- Read the committed-to-be row, not NEW: the claim's INSERT queues this
    -- check, and the later UPDATE that completes it must count.
    PERFORM 1 FROM idempotency_records
     WHERE key = NEW.key
       AND (response_status IS NULL OR response_body IS NULL);
    IF FOUND THEN
        RAISE EXCEPTION 'idempotency key % committed without a response', NEW.key
            USING ERRCODE = '23000';
    END IF;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd

CREATE CONSTRAINT TRIGGER idempotency_records_completed
    AFTER INSERT OR UPDATE ON idempotency_records
    DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW EXECUTE FUNCTION idempotency_records_check_completed();

-- +goose Down
DROP TRIGGER idempotency_records_completed ON idempotency_records;
DROP FUNCTION idempotency_records_check_completed();
