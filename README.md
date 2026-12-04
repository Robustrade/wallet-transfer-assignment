# Wallet Transfer Service

A Go/PostgreSQL service implementing [`ASSIGNMENT.md`](./ASSIGNMENT.md):
idempotent wallet transfers, stored balances, a double-entry ledger, explicit
transfer states, and concurrency-safe debits. See
[`docs/DESIGN.md`](./docs/DESIGN.md) for the consistency model and tradeoffs.

## Run

Docker with Compose is the only runtime requirement:

```shell
docker compose up --build
```

The API listens on `http://localhost:8080`.

Create two wallets:

```shell
curl -X POST http://localhost:8080/wallets \
  -H "Content-Type: application/json" \
  -d '{"id":"wallet_1","balance":1000}'

curl -X POST http://localhost:8080/wallets \
  -H "Content-Type: application/json" \
  -d '{"id":"wallet_2","balance":0}'
```

Transfer 100 minor units:

```shell
curl -i -X POST http://localhost:8080/transfers \
  -H "Content-Type: application/json" \
  -d '{
    "idempotencyKey":"abc123",
    "fromWalletId":"wallet_1",
    "toWalletId":"wallet_2",
    "amount":100
  }'
```

Repeating that request returns the byte-for-byte stored result and includes
`Idempotent-Replayed: true`. Reusing `abc123` with different transfer fields
returns `409 Conflict`.

Read a balance:

```shell
curl http://localhost:8080/wallets/wallet_1
```

## Develop and test

Go 1.24 is required. Integration tests start PostgreSQL 16 through
testcontainers, so Docker must be running.

```shell
go test -race ./...
gofmt -l .
go vet ./...
golangci-lint run ./...
```

If Ryuk cannot start in a restricted local Docker environment, run tests with
`TESTCONTAINERS_RYUK_DISABLED=true`; tests still terminate their PostgreSQL
container explicitly. CI always requires a working Docker provider and fails
rather than skipping the PostgreSQL suite.

The supplied CI workflow runs these checks directly with `CGO_ENABLED=1`.

## API

- `POST /transfers` — transfer a positive integer amount in minor units.
  Success is `201`; insufficient funds and self-transfers are `422`; a missing
  wallet is `404`; an idempotency conflict is `409`. Idempotency keys are
  limited to 255 bytes and wallet IDs to 128 bytes.
- `POST /wallets` — create a wallet from
  `{"id":"wallet_1","balance":1000}`. This setup endpoint keeps the assignment
  runnable.
- `GET /wallets/{id}` — read a wallet and its balance.
- `GET /healthz` — process health (not database readiness).

## Key guarantees

- One PostgreSQL transaction covers idempotency, wallet balance updates,
  transfer state, and both ledger entries.
- A durable idempotency record stores the request hash and original HTTP result.
- `SELECT ... FOR UPDATE` locks both wallets in ID order, preventing overspending
  and opposite-direction deadlocks.
- Database checks and unique constraints reinforce non-negative balances,
  transfer states, and one debit/credit type per transfer.
- `PENDING` never commits externally: each committed transfer is `PROCESSED` or
  `FAILED`.
