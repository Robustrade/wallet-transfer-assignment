CREATE TABLE idempotency_records (
    idempotency_key TEXT PRIMARY KEY CHECK (length(btrim(idempotency_key)) > 0),
    request_payload JSONB NOT NULL,
    response_status INTEGER,
    response_body BYTEA,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    completed_at TIMESTAMPTZ,
    CONSTRAINT idempotency_records_response_state_check CHECK (
        (response_status IS NULL AND response_body IS NULL AND completed_at IS NULL)
        OR
        (
            response_status IS NOT NULL
            AND response_status BETWEEN 100 AND 599
            AND response_body IS NOT NULL
            AND octet_length(response_body) > 0
            AND completed_at IS NOT NULL
        )
    )
);
