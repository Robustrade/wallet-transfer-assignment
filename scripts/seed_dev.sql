INSERT INTO wallets (id, balance)
VALUES
    ('dev-wallet-1', 100000),
    ('dev-wallet-2', 100000),
    ('dev-wallet-low-balance', 25),
    ('dev-wallet-zero', 0),
    ('dev-wallet-concurrency', 100000)
ON CONFLICT (id) DO NOTHING;
