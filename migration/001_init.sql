BEGIN;
CREATE TABLE wallets (
 id text PRIMARY KEY, balance bigint NOT NULL CHECK(balance >= 0),
 created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE transfers (
 id text PRIMARY KEY, from_wallet_id text NOT NULL REFERENCES wallets(id),
 to_wallet_id text NOT NULL REFERENCES wallets(id), amount bigint NOT NULL CHECK(amount > 0),
 status text NOT NULL CHECK(status IN ('PENDING','PROCESSED','FAILED')), failure_code text,
 created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now(),
 CHECK(from_wallet_id <> to_wallet_id), CHECK((status='FAILED') = (failure_code IS NOT NULL))
);
CREATE TABLE idempotency_records (
 key text PRIMARY KEY, request_signature text NOT NULL,
 transfer_id text NOT NULL UNIQUE REFERENCES transfers(id) DEFERRABLE INITIALLY DEFERRED,
 created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE ledger_entries (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 transfer_id text NOT NULL REFERENCES transfers(id), wallet_id text NOT NULL REFERENCES wallets(id),
 entry_type text NOT NULL CHECK(entry_type IN ('DEBIT','CREDIT')), amount_paise bigint NOT NULL CHECK(amount_paise>0),
 balance_after_paise bigint NOT NULL CHECK(balance_after_paise>=0),
 created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now(),
 UNIQUE(transfer_id,entry_type)
);
CREATE INDEX ledger_wallet_idx ON ledger_entries(wallet_id,id);
COMMIT;
