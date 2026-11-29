ALTER TABLE idempotency_records
    ALTER COLUMN request_payload TYPE BYTEA
    USING convert_to(request_payload::text, 'UTF8');
