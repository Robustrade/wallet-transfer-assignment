-- +goose Up
-- Replays must return the original response byte for byte. JSONB normalises
-- documents (it reorders keys and rewrites whitespace), so store the body
-- as the exact bytes that were sent.
ALTER TABLE idempotency_records
    ALTER COLUMN response_body TYPE BYTEA USING convert_to(response_body::text, 'UTF8');

-- +goose Down
ALTER TABLE idempotency_records
    ALTER COLUMN response_body TYPE JSONB USING convert_from(response_body, 'UTF8')::jsonb;
