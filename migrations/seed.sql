-- Optional development seed. Never reset an existing wallet's balance.
INSERT INTO wallets(id,opening_balance,balance)
VALUES ('wallet_1',10000,10000),('wallet_2',5000,5000)
ON CONFLICT(id) DO NOTHING;
