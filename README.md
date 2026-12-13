# Wallet Transfer Service

A wallet-to-wallet transfer service built with **Java 21, Spring Boot 3.3, and PostgreSQL**. Implements idempotent transfers with double-entry ledger bookkeeping and pessimistic concurrency control.

See [ASSIGNMENT.md](./ASSIGNMENT.md) for the original requirements and [APPROACH.md](./APPROACH.md) for design decisions.

## Prerequisites

- Java 21+
- Maven 3.9+
- Docker (for PostgreSQL via docker-compose, and for Testcontainers in tests)

## Quick Start

```bash
# Start PostgreSQL
docker compose up -d --wait

# Run the service (Flyway auto-migrates on startup)
JAVA_HOME=/opt/homebrew/opt/openjdk@21/libexec/openjdk.jdk/Contents/Home \
  mvn spring-boot:run

# Service runs at http://localhost:8080
```

## API

### Create Transfer

```bash
curl -s -X POST http://localhost:8080/transfers \
  -H 'Content-Type: application/json' \
  -d '{
    "idempotencyKey": "txn-001",
    "fromWalletId": "wallet_1",
    "toWalletId": "wallet_2",
    "amount": 100
  }' | jq
```

**Responses:**
- `200 OK` — transfer processed (or idempotent replay)
- `422 Unprocessable Entity` — insufficient funds (transfer marked FAILED)
- `409 Conflict` — idempotency key reused with different parameters
- `400 Bad Request` — validation error
- `404 Not Found` — wallet does not exist

### Get Transfer

```bash
curl -s http://localhost:8080/transfers/{id} | jq
```

### Get Wallet Balance

```bash
curl -s http://localhost:8080/wallets/wallet_1/balance | jq
```

## Running Tests

Tests use [Testcontainers](https://testcontainers.com/) — Docker must be running.

```bash
JAVA_HOME=/opt/homebrew/opt/openjdk@21/libexec/openjdk.jdk/Contents/Home \
  mvn test
```

### Test Coverage

| Category | Tests |
|----------|-------|
| Basic transfer | successful transfer, multi-step balance verification |
| Idempotency | replay, conflict (409), failed-transfer replay |
| Validation | self-transfer, invalid amount, missing fields, wallet not found |
| Ledger | entry count, debit/credit correctness, global balance invariant |
| Concurrency | parallel transfers, overspending prevention, duplicate key race |

## Architecture

```
controller/     → thin HTTP handlers, request validation
service/        → business logic, idempotency, transfer orchestration
repository/     → JPA persistence, pessimistic locking queries
domain/         → entities, enums, state transitions
dto/            → request/response records
exception/      → domain exceptions + global handler
```

## Schema

```
wallets           — id, balance (CHECK >= 0)
transfers         — id, idempotency_key (UNIQUE), from/to wallet, amount, status, failure_reason
ledger_entries    — id, wallet_id (FK), transfer_id (FK), type (DEBIT/CREDIT), amount
```

## Key Design Decisions

- **Pessimistic locking** with sorted wallet ID acquisition order prevents deadlocks
- **Idempotency via unique constraint** on `transfers.idempotency_key` — concurrent duplicates handled by controller retry
- **Insufficient funds → FAILED transfer** (key consumed, replayed on retry); wallet-not-found → rollback (key not consumed)
- **Double-entry ledger** with `UNIQUE(transfer_id, type)` ensures exactly one DEBIT + one CREDIT per transfer
- **Integer amounts** (BIGINT) avoid floating-point precision issues

## Seed Data

Flyway migration `V2__seed.sql` pre-creates three wallets:

| Wallet | Initial Balance |
|--------|----------------|
| wallet_1 | 1000 |
| wallet_2 | 500 |
| wallet_3 | 0 |
