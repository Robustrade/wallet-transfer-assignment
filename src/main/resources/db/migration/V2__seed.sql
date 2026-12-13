-- Development seed data: pre-create wallets for testing
INSERT INTO wallets (id, balance) VALUES ('wallet_1', 1000) ON CONFLICT DO NOTHING;
INSERT INTO wallets (id, balance) VALUES ('wallet_2', 500)  ON CONFLICT DO NOTHING;
INSERT INTO wallets (id, balance) VALUES ('wallet_3', 0)    ON CONFLICT DO NOTHING;
