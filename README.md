# Wallet transfer service

Use Python 3.11 or later and PostgreSQL 15 or later. Install the one dependency, create a database and start the demo from the repository root.

```sh
python3 -m pip install -r requirements.txt
createdb wallet
python3 -m wallet --db "dbname=wallet" --demo
```

`--db` takes a libpq connection string, so `PGHOST`, `PGUSER` and `PGPASSWORD` work as usual. The demo listens on `127.0.0.1:8000`. On a fresh database, `wallet_1` starts with 1000 minor units and `wallet_2` starts at zero. Restarting the demo keeps both balances. Use `--port` to change the port.

Send 100 minor units to `wallet_2` in a second terminal.

```sh
curl -i http://127.0.0.1:8000/transfers -H 'Content-Type: application/json' \
  -d '{"idempotencyKey":"abc123","fromWalletId":"wallet_1","toWalletId":"wallet_2","amount":100}'
```

The first request returns HTTP 201 with a `transferId` and state `PROCESSED`. On a fresh demo, the balances are now 900 and 100. Run the command again and you get the same transfer ID. The balances stay at 900 and 100. Change the amount but keep the key `abc123` and you get HTTP 409.

The tests need a running PostgreSQL and a role that can create schemas. Each test makes its own schema and drops it afterwards.

```sh
WALLET_TEST_DSN="dbname=postgres" python3 -m unittest -v
```

On macOS, `brew install postgresql@17 && brew services start postgresql@17` is enough. CI runs the same tests against a `postgres:17` service container, plus `ruff check .` and `ruff format --check .` with Ruff 0.11.13. See [the design note](DESIGN.md) for failure responses, locking and retry guarantees and [the schema](wallet/schema.sql) for database constraints.

## Audit

Run `python3 -m wallet --db "dbname=wallet" --check` to compare each stored balance with its opening amount plus credits minus debits and check every transfer. The command reads one consistent snapshot and exits with a nonzero status on a mismatch.

## How to Submit Assignment

1. **Fork this repository** to your own GitHub account.
2. Complete the assignment described in [`ASSIGNMENT.md`](./ASSIGNMENT.md).
3. **Raise a Pull Request** back to this repository (`main` branch) with your full solution.

Your PR branch should be named: `solution/<your-name>` (e.g., `solution/jane-doe`).
