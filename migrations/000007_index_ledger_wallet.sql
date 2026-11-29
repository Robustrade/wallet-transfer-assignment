CREATE INDEX ledger_entries_wallet_created_at_idx
    ON ledger_entries (wallet_id, created_at DESC);
