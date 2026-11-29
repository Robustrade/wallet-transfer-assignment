CREATE TABLE wallets (
    id TEXT PRIMARY KEY CHECK (length(btrim(id)) > 0),
    balance BIGINT NOT NULL DEFAULT 0 CHECK (balance >= 0),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
