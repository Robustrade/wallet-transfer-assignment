# AI Session Summary: Wallet Transfer Service

**Tool:** Claude Code (VS Code extension)
**Sessions:** 14, from 4 to 6 Dec 2026 (UTC). The raw transcripts are the `.jsonl` files in Claude Code's project folder for this workspace (`~/.claude/projects/…-wallet-transfer-app/`), not in this folder.

This file summarises those sessions in three parts: where the code started, what changed along the way (including where the direction was corrected), and which tests cover the result.

---

## 1. Starting status

At the first session, the project was an early-stage Go service built on Gin and pgx:

- **One route, `POST /transfer`.** It only looked up an existing transaction by idempotency key. No money moved, and a new key returned "not found".
- **Stubs:** `GetCustomerAccount` and `CheckTransactionDuplicity` were empty functions.
- **Database wiring:** the database connection was passed down through every layer from `main.go`, and a new connection was opened for each call. The database setup in `main.go` was commented out.
- **No tests**, no schema file in the repo, and no git repository.

---

## 2. How the work progressed

| # | Phase | What was done |
|---|---|---|
| 1 | Dependency injection | The connection pool is created once in `main.go` and passed down through constructors. Each layer depends on the layer below through a small interface defined where it is used. |
| 2 | Naming and JSON | JSON tags were made consistent (first snake_case, later camelCase to match the brief). `TransactionRepository` became `PostgresTransactionStore`. |
| 3 | Project layout | `main.go` moved to `cmd/wallet-transfer-app/`. The server and handler were merged into `internal/router`, and pool creation moved to `internal/database`. |
| 4 | Persistence layer | Stores for accounts, transactions and the ledger, grouped in one `Store` struct and built in one call. |
| 5 | Transfer logic | One database transaction per transfer. The stores accept a `DBTX` (the pool or a transaction). Both wallets are locked with `SELECT … FOR UPDATE` in `account_id` order, all business checks run inside the transaction, and a debit and a credit ledger entry are written. A unique index on the idempotency key resolves concurrent duplicates. |
| 6 | Wiring cleanup | `main.go` builds the service. The router depends on a one-method `TransferService` interface and never sees the pool. |
| 7 | Assignment tests | Once the assignment brief was shared, tests were written for every requirement and run against Postgres. The failures showed where the code fell short, and the code was then fixed until every test passed. |
| 8 | Naming pass | Every struct and variable uses the same names for the same thing: `SourceAccountID` / `DestinationAccountID` from the HTTP request down to the database row. Every JSON tag is now snake_case and matches its column in the schema (now `db/migrations`), including the API (`idempotency_key`, `source_account_id`, `destination_account_id`). |
| 9 | Migrations | `db/schema.sql` became `db/migrations/0001_init.sql`. `make migrate` applies each new file in `db/migrations` once and records it in `schema_migrations`, and `make seed` does the same for `db/seed`. Tests load the same migration files. `0002` rejects any commit that leaves a transfer `PENDING`. |
| 10 | Failure reasons | `0003` adds `failure_reason`: a `FAILED` transfer stores why it failed, and a retry with the same key gets the original error instead of a generic one (see 3b, Failed transfers). |
| 11 | Constants, errors and settings | Each package keeps its constants in `constants.go` and its sentinel errors in `errors.go`. Runtime settings (database URLs, server address, shutdown timeout, pool sizes) are read by `internal/config` from the environment, then `.env`, then built-in defaults. `.env.example` lists them, and `make` reads the same `.env`. |

---

## 3. Deviations observed

### 3a. Changes of direction during development

These are the points where the developer rejected or corrected an AI suggestion, or asked for a claim to be checked.

| What the AI proposed or did | What happened |
|---|---|
| Restructured the project into a Clean/Hexagonal layout (`domain/`, `usecase/`, `adapter/`) | **Rejected and reverted** from a backup. The simpler handler → service → repository layout was kept. |
| Added a `DBTX` interface, compile-time interface assertions and duplicated interfaces | **Removed** as unnecessary abstraction. `DBTX` was later **brought back deliberately**, because the stores needed to run inside a transaction. |
| Had the router build the service from the database pool | **Questioned:** the router should not know about the pool. Wiring moved to `main.go`, and the router now takes a `TransferService` interface. |
| Used snake_case JSON keys | **Changed to camelCase** (`idempotencyKey`, `fromWalletId`, `toWalletId`) to match the brief. |
| Renamed the API struct fields to `FromWalletID` / `ToWalletID` so that they matched the camelCase JSON keys | **Rejected:** source and destination account ids had different names in different layers. All layers now use `SourceAccountID` / `DestinationAccountID`. |
| Changed only the database structs back to snake_case and kept the API in camelCase because of the brief | **Overruled:** the database uses snake_case, so every JSON tag was changed to snake_case, the API included. See 3c. |
| Proposed migrating `wallet_db` to add the missing `failure_reason` column after `POST /transfers` returned 500 | **Rejected:** the column was removed from the code and from `db/schema.sql` instead. A retry of a failed transfer then got a generic `ErrTransferFailed` rather than the original reason. **Later reversed:** migration `0003_transaction_failure_reason.sql` added the column properly (see 3b, Failed transfers). |
| Based the first database-layer draft on guessed table names | **Corrected** against the real `wallet_db` schema. |
| Said `db/schema.sql` was "copied out of wallet_db" without having checked it | **Challenged.** The file was then loaded into an empty database and compared with `wallet_db` through the Postgres system catalogs: columns, constraints and indexes are identical. |

### 3b. Gaps between the code and the assignment, found by the tests

The tests were written from the assignment brief before the missing behaviour existed (the brief's Red → Green order). The first run reported 19 scenarios passing and 12 failing. A re-run in the next session counted 16 failing checks: 10 at the HTTP level and 6 in the service. Every gap was then fixed:

| Assignment section | Gap | Fix |
|---|---|---|
| 1. Create Transfer | The route was `/transfer`, with snake_case fields and a 202 response. | `POST /transfers` and 201 on success. The fields were changed to camelCase here, then back to snake_case in the naming pass (phase 8). |
| 1. Validation | Missing fields, a negative amount and an empty key were not rejected. | `binding:"required"` on every field. An empty key returns 400. |
| 4. Transfer states | Successful transfers were stored as `COMPLETED`. | `PENDING → PROCESSED` and `PENDING → FAILED`, enforced by a `CHECK` constraint. |
| 4. Failed transfers | Rejected transfers were not recorded, so a retry could succeed later and break exactly-once. | Business failures are committed as `FAILED`. The reason is stored as a code in `failure_reason` (`INSUFFICIENT_FUNDS`, `ACCOUNT_NOT_ACTIVE`, `CURRENCY_MISMATCH`), set in the same `UPDATE` as `FAILED`. A retry of the same key gets the original error and status code and never executes. A `CHECK` allows a reason only on `FAILED` rows. Transfers that failed before migration 0003 have no reason, and a retry of one gets the generic `ErrTransferFailed` (422). |
| 4. Safe state changes | `UpdateStatus` allowed any change, for example `COMPLETED → PENDING`. | `UPDATE … WHERE status = 'PENDING'`. A finished transfer cannot change state. |
| Idempotency | A key reused with a different amount or different wallets silently returned the old result. | The stored transfer is compared with the request, and a mismatch returns 422. |

Requirements that were already met before these fixes: locking, double-entry ledger writes, atomic rollback, deadlock avoidance and concurrent duplicate handling.

### 3c. Known trade-offs and open items

- **API field names differ from the brief:** the brief uses camelCase (`idempotencyKey`, `fromWalletId`, `toWalletId`). The API uses snake_case names that match the database (`idempotency_key`, `source_account_id`, `destination_account_id`), so a client written against the brief gets a 400.
- **Schema changes are migration files:** `wallet_db` and the test schemas are both built from `db/migrations`. `make migrate` applies each file once and records it in `schema_migrations`, so a change must be a new file: an edit to an applied file never reaches `wallet_db`. On 6 Dec 2026 a schema-only dump of `wallet_db` (0001–0003 applied) matched one built fresh from the migrations, and its 10 seeded transfers are all `PROCESSED`.
- **Unknown wallets:** a transfer to or from a wallet that doesn't exist is not recorded, because foreign keys require existing wallets. A retry runs again and gets the same 404.
- **Key-reuse detection:** this compares the request with the stored transfer. The `idempotency_keys` table in the schema (request hash and saved response) is not used.
- **Unused code:** `internal/wallet/account` holds only a `WalletAccount` struct that nothing imports. `models.Idempotency` and `models.WalletCustomer` are unused.
- **Indexes:** `ledger_entries(ledger_transaction_id)` is indexed (0001). `ledger_entries(account_id)` is not, so `ListEntriesByAccountID` scans the whole table.
- **No database means failed tests, not skipped ones:** `TEST_DATABASE_URL` (environment or `.env`) defaults to `postgres://localhost:5432/wallet_test`, so `testdb.Open` never returns `ErrNoDatabase`. The skip path in `router_test.go` is dead code, and its comments are out of date.
- **Optional extras** from the brief (balance API, transfer history API, metrics) are not implemented.

---

## 4. Tests covered

There are 22 test functions, several with table-driven subtests. **All pass with `-race`** against Postgres (last run 6 Dec 2026).

### Service tests: [internal/wallet/transaction/transfer_test.go](../internal/wallet/transaction/transfer_test.go)

These call `InitiateTransfer` against a real database.

| Area | Test | What it shows |
|---|---|---|
| Transfer execution | `MovesMoneyBetweenWallets` | The source is debited and the destination credited by the exact amount. |
| | `RejectedTransfersHaveNoSideEffects` | Each of the 8 rejection kinds (zero amount, same wallet, unknown source or destination, insufficient funds, frozen or closed wallet, currency mismatch) returns its own error and changes no balance, and a retry with the same key gets the same error. |
| | `IsAtomicWhenAStepFailsMidway` | A database trigger makes the CREDIT insert fail. Everything rolls back, and a retry with the same key then succeeds exactly once. |
| Ledger | `TransferWritesOneDebitAndOneCredit` | Exactly two entries: DEBIT on the source and CREDIT on the destination. |
| | `StaysConsistentUnderConcurrentRandomTransfers` | After 200 random concurrent transfers, debits equal credits, every balance matches its ledger, and the total money is unchanged. |
| Idempotency | `RetryReturnsOriginalResultWithoutTransferringAgain` | A retry returns the original response and moves no money. |
| | `ConcurrentDuplicatesExecuteOnce` | 20 simultaneous requests with the same key produce one transfer. |
| | `RetryOfFailedTransferStaysFailed` | A retry after the wallet is topped up still fails with the original `ErrInsufficientFunds` and moves no money. |
| | `KeyReusedForDifferentTransferIsRejected` | The same key with a different request is rejected. |
| | `MissingKeyIsRejected` | A request with no key is rejected. |
| Transfer states | `SuccessfulTransferEndsProcessed` | A successful transfer ends in `PROCESSED`. |
| | `RejectedTransferEndsFailed` | A rejected transfer ends in `FAILED` with failure reason `INSUFFICIENT_FUNDS`. |
| | `FinalStatesCannotChange` | `PROCESSED` and `FAILED` cannot move to any other state. |
| Concurrency | `NoDoubleSpending` | 50 concurrent transfers of 100 from a wallet holding 1000: exactly 10 succeed, and the balance ends at 0. |
| | `OppositeDirectionTransfersDoNotDeadlock` | 25 A→B and 25 B→A transfers at once all succeed. |

### HTTP tests against the database: [internal/router/router_test.go](../internal/router/router_test.go)

| Test | What it shows |
|---|---|
| `PostTransfers_CreatesTransfer` | `POST /transfers` returns 201 with the transfer in snake_case JSON. |
| `PostTransfers_RetryReturnsOriginalResponse` | A retry gets the same response body as the original request. |
| `PostTransfers_RejectsInvalidRequests` | A missing key, missing wallet ids, a missing or negative amount, or the same wallet on both sides each return 400. |

These tests need the test database, like the service tests.

### HTTP tests with a fake service: [internal/router/handler_test.go](../internal/router/handler_test.go)

These run without a database.

| Test | What it shows |
|---|---|
| `MakeTransfer_MapsServiceErrorsToStatusCodes` | Every service error maps to its status code (400, 404 or 422). A wrapped error still matches, and an unknown error returns 500. |
| `MakeTransfer_HidesUnexpectedErrors` | The client sees only `{"error":"internal error"}`, never database details. |
| `MakeTransfer_PassesRequestAndReturnsResponse` | The JSON reaches the service as the right struct, and the response comes back as 201. |
| `MakeTransfer_InvalidBodyNeverReachesService` | Malformed JSON gets a 400 before the service is called. |

### How to run

```bash
make test                       # creates wallet_test if missing, then go test -count=1 ./...
go test -race -count=1 ./...    # same, with the race detector (wallet_test must exist)
```

Tests connect to `TEST_DATABASE_URL`, from the environment or `.env` (default `postgres://localhost:5432/wallet_test`). Each test package loads every file in `db/migrations` into its own Postgres schema, so `wallet_db` is never touched. If that database cannot be reached, every package fails, including the router package with the fake-service tests, because its `TestMain` exits on any error from `testdb.Open`.
