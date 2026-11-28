CREATE INDEX transfers_to_wallet_created_at_idx
    ON transfers (to_wallet_id, created_at DESC);
