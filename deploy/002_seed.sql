INSERT INTO wallets(id,balance) VALUES ('wallet_1',100000),('wallet_2',25000),('wallet_3',0)
ON CONFLICT (id) DO NOTHING;
