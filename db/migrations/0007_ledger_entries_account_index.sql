-- A wallet's ledger history (PostgresLedgerStore.ListEntriesByAccountID: WHERE
-- account_id = $1 ORDER BY created_at DESC LIMIT n) scanned the whole table. This
-- index matches both the filter and the order, so the newest n entries are read
-- straight from it with no sort. It also serves the account_id foreign key.
--
-- Plain CREATE INDEX, because `make migrate` runs each file in a transaction; on a
-- large live table it would be built with CREATE INDEX CONCURRENTLY outside one.
CREATE INDEX ledger_entries_account_id_created_at_idx ON ledger_entries (account_id, created_at DESC);
