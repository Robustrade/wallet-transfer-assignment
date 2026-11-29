CREATE INDEX transfers_from_wallet_created_at_idx
    ON transfers (from_wallet_id, created_at DESC);
