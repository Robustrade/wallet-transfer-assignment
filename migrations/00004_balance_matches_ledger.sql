-- Make the database, not the Go code, guarantee that every wallet balance
-- equals the sum of its ledger entries.
--
-- 00002 already checks that a transfer's legs balance. It did not check the
-- wallets themselves: an UPDATE of wallets.balance with a wrong value (a
-- lost update, say) committed cleanly. Two rules close that gap:
--
--   1. Running balance. Each new ledger entry's balance_after must equal the
--      wallet's previous balance_after (0 for its first entry) plus or minus
--      the amount. By induction, balance_after is the wallet's ledger sum.
--   2. Balance matches the ledger. At COMMIT, every wallet written or posted
--      to must have balance = its latest balance_after (0 with no entries).
--
-- Together: wallets.balance = SUM(ledger) for every wallet, at every commit.

-- +goose Up

-- Finds a wallet's latest entry in one index probe.
CREATE INDEX ledger_entries_wallet_id_idx ON ledger_entries (wallet_id, id);

-- +goose StatementBegin
CREATE FUNCTION ledger_entries_check_running_balance() RETURNS trigger
LANGUAGE plpgsql AS $$
DECLARE
    prev     BIGINT;
    expected BIGINT;
BEGIN
    -- Serialize entries per wallet even for a writer that did not lock the
    -- wallet first. The service already holds this lock, so for it this is
    -- free; it takes no lock stronger than the one the service takes.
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

CREATE TRIGGER ledger_entries_running_balance
    BEFORE INSERT ON ledger_entries
    FOR EACH ROW EXECUTE FUNCTION ledger_entries_check_running_balance();

-- +goose StatementBegin
CREATE FUNCTION assert_wallet_matches_ledger(p_wallet_id TEXT) RETURNS void
LANGUAGE plpgsql AS $$
DECLARE
    bal  BIGINT;
    last BIGINT;
BEGIN
    SELECT balance INTO bal FROM wallets WHERE id = p_wallet_id;
    IF NOT FOUND THEN
        RETURN; -- foreign keys report entries for missing wallets
    END IF;
    SELECT balance_after INTO last
      FROM ledger_entries
     WHERE wallet_id = p_wallet_id
     ORDER BY id DESC
     LIMIT 1;
    IF bal IS DISTINCT FROM COALESCE(last, 0) THEN
        RAISE EXCEPTION 'wallet % balance % does not match its ledger (%)',
            p_wallet_id, bal, COALESCE(last, 0)
            USING ERRCODE = '23000';
    END IF;
END;
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION wallets_check_matches_ledger() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    PERFORM assert_wallet_matches_ledger(NEW.id);
    RETURN NULL;
END;
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION ledger_entries_check_matches_wallet() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    PERFORM assert_wallet_matches_ledger(NEW.wallet_id);
    RETURN NULL;
END;
$$;
-- +goose StatementEnd

-- Deferred to COMMIT, so the balance update and the ledger insert can come
-- in either order inside the transaction.
CREATE CONSTRAINT TRIGGER wallets_balance_matches_ledger
    AFTER INSERT OR UPDATE OF balance ON wallets
    DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW EXECUTE FUNCTION wallets_check_matches_ledger();

CREATE CONSTRAINT TRIGGER ledger_entries_wallet_matches
    AFTER INSERT ON ledger_entries
    DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW EXECUTE FUNCTION ledger_entries_check_matches_wallet();

-- +goose Down
DROP TRIGGER ledger_entries_wallet_matches ON ledger_entries;
DROP TRIGGER wallets_balance_matches_ledger ON wallets;
DROP FUNCTION ledger_entries_check_matches_wallet();
DROP FUNCTION wallets_check_matches_ledger();
DROP FUNCTION assert_wallet_matches_ledger(TEXT);
DROP TRIGGER ledger_entries_running_balance ON ledger_entries;
DROP FUNCTION ledger_entries_check_running_balance();
DROP INDEX ledger_entries_wallet_id_idx;
