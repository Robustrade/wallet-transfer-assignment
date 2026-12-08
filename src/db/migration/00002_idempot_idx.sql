-- +goose Up
-- +goose NO TRANSACTION
CREATE INDEX CONCURRENTLY idempotency_key_transfers ON transfers(idempotency_key);

-- +goose Down
DROP INDEX IF EXISTS idempotency_key_transfers;
