# Wallet Transfer Service

A small wallet-to-wallet transfer API built with Go, Gin and PostgreSQL.

## Design summary

- All money is stored as `BIGINT` minor units (for INR, paise). Example: ₹100.00 is sent as `10000`.
- The transfer, wallet balance changes, two ledger entries and final idempotency response are committed in one PostgreSQL transaction.
- Wallet rows are locked using `SELECT ... ORDER BY wallet_id FOR UPDATE`. Consistent lock ordering reduces deadlock risk and prevents two requests from spending the same balance.
- `idempotency_records.idempotency_key` is a primary key. A repeated key with the same request returns the stored response; reuse with a different payload returns HTTP 409.
- A deferred PostgreSQL constraint trigger validates that every `PROCESSED` transfer has exactly two equal-value ledger entries.
- Ledger entries are immutable.

## Requirements

- Go 1.23+
- PostgreSQL 14+

## Setup

1. Create the database:

```sql
CREATE DATABASE wallet_transfer;
```

2. Apply the schema:

```bash
psql "postgres://postgres:YOUR_PASSWORD@localhost:5432/wallet_transfer?sslmode=disable" -f database/schema.sql
```

3. Configure environment:

```bash
cp .env.example .env
```

Set `DATABASE_URL` to your local PostgreSQL connection string. Export it in your terminal (Go does not automatically load `.env`):

PowerShell:

```powershell
$env:DATABASE_URL="postgres://postgres:YOUR_PASSWORD@localhost:5432/wallet_transfer?sslmode=disable"
$env:APP_PORT="8080"
```

macOS/Linux:

```bash
export DATABASE_URL="postgres://postgres:YOUR_PASSWORD@localhost:5432/wallet_transfer?sslmode=disable"
export APP_PORT=8080
```

4. Install dependencies and start:

```bash
go mod tidy
go run ./cmd/api
```

Health check: `GET http://localhost:8080/health`

## Create a transfer

`POST http://localhost:8080/transfers`

```json
{
  "idempotencyKey": "demo-transfer-001",
  "fromWalletId": "wallet_1",
  "toWalletId": "wallet_2",
  "amount": 10000
}
```

`amount` is in paise. `10000` means ₹100.00.

A successful response is HTTP 201:

```json
{
  "transferId": 1,
  "status": "PROCESSED",
  "fromWalletId": "wallet_1",
  "toWalletId": "wallet_2",
  "amount": 10000,
  "message": "transfer completed successfully"
}
```

Send the exact request again with the same idempotency key: the original response is returned and no second transfer is created. Reuse the key with a different amount or wallet pair: HTTP 409.

## Test

Create a separate test database and apply `database/schema.sql` to it. Then set `TEST_DATABASE_URL` and run:

```bash
go test ./...
```

The PostgreSQL integration tests cover transfer execution, idempotent retries and concurrent debits. They skip when `TEST_DATABASE_URL` is not set.

## API behavior

| Scenario | HTTP | Result |
|---|---:|---|
| Successful transfer | 201 | `PROCESSED` |
| Same key and same payload | Original status | Original response |
| Same key, different payload | 409 | Key conflict |
| Insufficient balance | 422 | `FAILED`, no ledger entries |
| Wallet not found | 404 | `FAILED` response |
| Invalid request | 400 | Validation error |
| Unexpected database error | 500 | Transaction rolls back |

## Important transaction boundary

The idempotency claim, transfer row, wallet updates, ledger inserts, transfer state update and saved API response all belong to one transaction. If any database operation fails before commit, PostgreSQL rolls the entire operation back. A client retry can then safely try again.

## AI usage disclosure (edit this to match your actual use)

This project was developed with assistance from ChatGPT (GPT-6). I used it to discuss the design, review transaction and idempotency edge cases, generate an initial project scaffold, and explain implementation choices. I reviewed and tested the code, adjusted it as needed, and can explain the database schema, transaction boundary, row locking, idempotency behavior and tests.

The AI conversation transcript should be attached separately or added to the repository if required by the assignment. Do not claim this README is a transcript of the complete session.
