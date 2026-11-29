-- The balance guards from 00004 treat a wallet's highest ledger id as its
-- latest entry. That holds only if ids increase per wallet, which nothing
-- enforced: an entry inserted with OVERRIDING SYSTEM VALUE, or one whose
-- id was allocated before its writer took the wallet lock, could land
-- below the latest id. It then passed the running-balance check while the
-- deferred check still read the older, higher-id entry, so the ledger
-- changed without the wallet balance changing.
--
-- The running-balance trigger now also requires, under the wallet lock,
-- that a new entry's id is above every existing id for that wallet.

-- +goose Up
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION ledger_entries_check_running_balance() RETURNS trigger
LANGUAGE plpgsql AS $$
DECLARE
    prev_id  BIGINT;
    prev     BIGINT;
    expected BIGINT;
BEGIN
    -- Serialize entries per wallet even for a writer that did not lock the
    -- wallet first. The service already holds this lock, so for it this is
    -- free; it takes no lock stronger than the one the service takes.
    PERFORM 1 FROM wallets WHERE id = NEW.wallet_id FOR NO KEY UPDATE;

    SELECT id, balance_after INTO prev_id, prev
      FROM ledger_entries
     WHERE wallet_id = NEW.wallet_id
     ORDER BY id DESC
     LIMIT 1;

    IF prev_id IS NOT NULL AND NEW.id <= prev_id THEN
        RAISE EXCEPTION 'ledger entry % for wallet % is out of order: the wallet''s latest entry is %',
            NEW.id, NEW.wallet_id, prev_id
            USING ERRCODE = '23000';
    END IF;

    expected := COALESCE(prev, 0)
              + CASE NEW.direction WHEN 'CREDIT' THEN NEW.amount ELSE -NEW.amount END;
    IF NEW.balance_after IS DISTINCT FROM expected THEN
        RAISE EXCEPTION 'ledger entry for wallet % has balance_after %, expected % (previous %, then % %)',
            NEW.wallet_id, NEW.balance_after, expected, COALESCE(prev, 0), NEW.direction, NEW.amount
            USING ERRCODE = '23000';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION ledger_entries_check_running_balance() RETURNS trigger
LANGUAGE plpgsql AS $$
DECLARE
    prev     BIGINT;
    expected BIGINT;
BEGIN
    PERFORM 1 FROM wallets WHERE id = NEW.wallet_id FOR NO KEY UPDATE;
    SELECT balance_after INTO prev
      FROM ledger_entries
     WHERE wallet_id = NEW.wallet_id
     ORDER BY id DESC
     LIMIT 1;
    expected := COALESCE(prev, 0)
              + CASE NEW.direction WHEN 'CREDIT' THEN NEW.amount ELSE -NEW.amount END;
    IF NEW.balance_after IS DISTINCT FROM expected THEN
        RAISE EXCEPTION 'ledger entry for wallet % has balance_after %, expected % (previous %, then % %)',
            NEW.wallet_id, NEW.balance_after, expected, COALESCE(prev, 0), NEW.direction, NEW.amount
            USING ERRCODE = '23000';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
