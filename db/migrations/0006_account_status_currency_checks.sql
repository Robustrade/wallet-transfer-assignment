-- A wallet's status must be one the service handles, and its currency an ISO-4217
-- code in the same format transactions.currency already requires. Before this, any
-- string could be stored and the service would treat it as "not ACTIVE".
--
-- Checked against existing rows too: the migration fails if a wallet breaks either rule.
ALTER TABLE accounts
    ADD CONSTRAINT accounts_status_check CHECK (status IN ('ACTIVE', 'FROZEN', 'CLOSED')),
    ADD CONSTRAINT accounts_currency_check CHECK (currency ~ '^[A-Z]{3}$');
