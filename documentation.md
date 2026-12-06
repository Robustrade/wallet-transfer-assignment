# Wallet Transfer Service: Design Documentation

This document describes how the wallet transfer service is built. It covers the main design decisions, the database schema and why it is shaped this way, the trade-offs, and where the solution still falls short of [ASSIGNMENT.md](ASSIGNMENT.md).

Contents:

1. [Overview](#1-overview)
2. [Architecture](#2-architecture)
3. [Design decisions](#3-design-decisions)
4. [Schema decisions](#4-schema-decisions)
5. [Behaviour under retries, duplicates and concurrency](#5-behaviour-under-retries-duplicates-and-concurrency)
6. [Trade-offs](#6-trade-offs)
7. [Gaps against ASSIGNMENT.md](#7-gaps-against-assignmentmd)
8. [Testing](#8-testing)
9. [Running the service](#9-running-the-service)

---

## 1. Overview

The service has one endpoint, `POST /transfers`. It moves money between two wallets and guarantees four things:

- **Exactly once per idempotency key.** A retry returns the original result, or the original error, and never moves money a second time.
- **Atomic.** Balances, ledger and transfer record are written in one Postgres transaction. Either all of it is saved or none of it is.
- **Double-entry.** Every successful transfer writes exactly one DEBIT and one CREDIT. A trigger checks this at commit.
- **Safe under concurrency.** Both wallet rows are locked in a fixed order, so there is no double spending and no deadlock.

**Stack:** Go 1.25, Gin for HTTP, pgx v5 with a connection pool, PostgreSQL. Migrations are plain SQL files applied by the `Makefile`.

**Request and response:**

```http
POST /transfers
Content-Type: application/json

{
  "idempotency_key": "abc123",
  "source_account_id": "01a23da9-a8bf-724e-b3ba-30a3392bc201",
  "destination_account_id": "01a23da9-a8bf-7962-ab07-ce39d866ac3c",
  "amount": 100
}
```

```http
HTTP/1.1 201 Created

{
  "idempotency_key": "abc123",
  "source_account_id": "01a23da9-a8bf-724e-b3ba-30a3392bc201",
  "destination_account_id": "01a23da9-a8bf-7962-ab07-ce39d866ac3c",
  "amount": 100,
  "status": "PROCESSED"
}
```

`amount` is an integer in minor units (paise for INR). Wallet ids are UUIDs.

**Error responses** (body: `{"error": "<message>"}`):

| Status | Cause |
|---|---|
| 400 | Malformed JSON, missing field, blank idempotency key, key over 255 characters or containing control characters, zero or negative amount, amount above 9,223,372,036,854,775,807 (the largest `bigint`), account id that is not a UUID, same wallet on both sides, currency mismatch |
| 404 | Source or destination wallet does not exist |
| 422 | Wallet not `ACTIVE`, insufficient funds, destination balance would go past the largest `bigint`, idempotency key reused for a different transfer, retry of a failed transfer that has no stored reason |
| 503 | A database timeout cut the transfer short, for example while waiting for a busy wallet's lock. Nothing was saved. The response has `Retry-After: 1`, and a retry with the same idempotency key is safe. |
| 500 | Any other error. The client sees only `{"error":"internal error"}`. |

---

## 2. Architecture

```
cmd/wallet-transfer-app/main.go        wiring: config → pool → service → router → http.Server
cmd/test-report/                       dev tool: runs the tests and writes TEST_REPORT.md (make test-report)
internal/
  config/                              settings from env, then .env, then defaults
  database/                            creates the single pgx pool
  router/                              HANDLER: Gin routes, JSON binding, error → status mapping
  models/                              request/response DTOs
  wallet/transaction/                  SERVICE: transfer workflow, idempotency, business rules
  wallet-persistance-db/               REPOSITORY: account, transaction and ledger stores (SQL only)
  testdb/                              test helper: builds a fresh schema from db/migrations
db/migrations/                         schema, applied once each, in file-name order
db/seed/                               demo data
```

Dependencies point one way: handler → service → repository → Postgres.

- **Handler** ([internal/router/handler.go](internal/router/handler.go)). Binds and validates JSON, calls the service, and maps sentinel errors to status codes. It depends on a one-method `TransferService` interface defined where it is used, so it never sees the pool and can be tested with a fake.
- **Service** ([internal/wallet/transaction/transactions.go](internal/wallet/transaction/transactions.go)). Owns the transfer workflow: input checks, the idempotency fast path, the database transaction boundary, business rules (`checkTransfer`), and rebuilding the original result for a retry (`originalResult`).
- **Repository** ([internal/wallet-persistance-db/](internal/wallet-persistance-db/)). Three stores (`Accounts`, `Transactions`, `Ledger`) grouped in a `Store`. Each one runs on a `DBTX` interface that both `*pgxpool.Pool` and `pgx.Tx` satisfy. The service builds a `Store` on a `pgx.Tx`, so every store call in a transfer shares one transaction. The stores hold SQL and nothing else.
- **Database.** Constraints and triggers are the last line of defence for the invariants (section 4). The Go code is not the only thing keeping the data correct.

### Transfer flow

```mermaid
sequenceDiagram
    participant C as Client
    participant H as Handler
    participant S as Service
    participant DB as Postgres

    C->>H: POST /transfers
    H->>H: bind + validate JSON (400 on failure)
    H->>S: InitiateTransfer(req)
    S->>S: validateRequest: key not blank, ≤ 255 chars, no control chars; 0 < amount ≤ max bigint; source ≠ destination
    S->>DB: SELECT transfer by idempotency_key (outside tx)
    alt key already used
        DB-->>S: stored transfer
        S-->>H: original result, original error, or ErrIdempotencyKeyReused
    else new key
        S->>DB: BEGIN
        S->>DB: SELECT both accounts ORDER BY account_id FOR UPDATE
        S->>DB: INSERT transfer (PENDING): unique key claims the request
        alt business rule fails
            S->>DB: UPDATE → FAILED + failure_reason
            S->>DB: COMMIT
            S-->>H: rule error
        else rules pass
            S->>DB: UPDATE source balance, UPDATE destination balance
            S->>DB: INSERT ledger_transaction, DEBIT entry, CREDIT entry
            S->>DB: UPDATE → PROCESSED
            S->>DB: COMMIT (deferred triggers verify ledger + no PENDING)
            S-->>H: response
        end
    end
    H-->>C: 201 / 4xx / 500
```

The code is at [transactions.go:28-134](internal/wallet/transaction/transactions.go#L28-L134).

---

## 3. Design decisions

### D1. One database transaction per transfer

Every read and write that decides or records a transfer happens inside one `pool.Begin` … `Commit` ([transactions.go:59-134](internal/wallet/transaction/transactions.go#L59-L134)). A `defer tx.Rollback` undoes everything on any early return.

**Why:** atomicity comes from Postgres, not from compensating logic in the application. A crash, a lost connection or a failed insert halfway through leaves no trace, and a retry with the same key runs again from the start. `TestTransfer_IsAtomicWhenAStepFailsMidway` checks this by making the CREDIT insert fail with a trigger.

### D2. Pessimistic row locks, taken in `account_id` order

```sql
SELECT … FROM accounts WHERE account_id IN ($1, $2) ORDER BY account_id FOR UPDATE
```

([accounts.go:71-91](internal/wallet-persistance-db/accounts.go#L71-L91))

- **`FOR UPDATE`** serialises every transfer that touches a given wallet. The balance check and the balance write happen under the same lock, so there is no read-then-write race and no double spending.
- **One statement, ordered by `account_id`.** Both locks are always taken in the same global order. An A→B and a B→A transfer running at the same time therefore cannot deadlock (`TestConcurrency_OppositeDirectionTransfersDoNotDeadlock`).
- **Isolation level stays at the default, `READ COMMITTED`.** `FOR UPDATE` always sees the latest committed row, so a stricter level is not needed. Serialization failures, and the retry loop they would require, are avoided.
- **Waits are bounded.** Every pooled connection gets three Postgres timeouts ([database.SetSessionTimeouts](internal/database/postgres.go)):
  - `lock_timeout` (3s) caps the wait for a wallet's lock.
  - `statement_timeout` (5s) caps any single statement.
  - `idle_in_transaction_session_timeout` (10s) makes Postgres end a session that stalls while holding locks, which frees the wallet for everyone else.

  A transfer cut short this way rolls back with nothing saved, not even its idempotency key. The service returns `ErrTransferBusy` (503, `Retry-After: 1`), and a retry with the same key runs it again from the start. All three timeouts are well under the 30s HTTP write timeout, so the database gives up first and the client gets a clean error instead of a dropped connection.

**Alternatives considered:**

- **Optimistic locking** (a version column with compare-and-swap). Every conflict would need an application-level retry loop. Under contention on a hot wallet, that turns into many wasted round trips.
- **`SERIALIZABLE`.** Correct, but failed transactions must be retried by the caller.
- **A conditional decrement**, `UPDATE … SET balance = balance - $1 WHERE balance >= $1`. Fast, but it splits the business checks (status, currency) from the debit. It also does not cover recording a FAILED transfer under the same lock.

### D3. Stored balance, with the ledger as the audit trail

`accounts.balance` is stored and updated during the transfer. The brief allowed either a stored or a derived balance. A stored balance makes a balance check one indexed row read, which keeps the time under lock short. The ledger records every movement, and a database `CHECK (balance >= 0)` is a backstop against a negative balance.

Absolute values are written (`SET balance = $2`) rather than `balance = balance - $2`. This is safe only because the row is locked ([transactions.go:101](internal/wallet/transaction/transactions.go#L101)).

### D4. Idempotency is a unique key on the transfer record

There is no separate idempotency table in the write path. `transactions.idempotency_key` is `UNIQUE`, and the `PENDING` insert is what claims the key ([transactions.go:76-88](internal/wallet/transaction/transactions.go#L76-L88)).

1. **Fast path:** read the transfer by key outside a transaction. If it exists, return `originalResult`.
2. **Slow path:** inside the transfer transaction, `INSERT` the transfer. If a concurrent request holding the same key has committed first, the unique index raises `23505`. The store maps it to `ErrDuplicateIdempotencyKey`, and the service re-reads the winner's row and returns its result ([transactions.go:42-50](internal/wallet/transaction/transactions.go#L42-L50)).
3. **Key-reuse check:** `originalResult` compares the stored source, destination and amount with the request. A mismatch returns `ErrIdempotencyKeyReused` (422) instead of silently returning the old result.

**Why:** the key and the effect commit together in one row and one transaction. A key cannot exist without its transfer, and a transfer cannot exist without its key. The guarantee is durable across process restarts, because it lives in Postgres and not in memory.

### D5. Rejected transfers are recorded as `FAILED`

When a business rule fails (wallet not active, currency mismatch, insufficient funds, or a destination balance that would pass the largest `bigint`), the `PENDING` row is moved to `FAILED` with a `failure_reason` code and committed ([transactions.go:90-99](internal/wallet/transaction/transactions.go#L90-L99)).

**Why:** without a record, a retry after a top-up could succeed. The client would then see "insufficient funds" first and "success" later for the same key, which breaks exactly-once. Storing the reason lets a retry get back the same error and status code (`TestIdempotency_RetryOfFailedTransferStaysFailed`).

Failures that happen before the key is claimed, such as an unknown wallet or invalid input (`validateRequest`), are **not** recorded. They have no side effects, and a retry returns the same 4xx again.

### D6. `PENDING` never survives a commit

`PENDING` exists only inside the transaction that creates the transfer. Migration [0002](db/migrations/0002_no_committed_pending_transfers.sql) adds a deferred constraint trigger that rejects any commit leaving a transfer `PENDING`.

**Why:** there is no external processor or async step, so a committed `PENDING` row could only mean a bug. Ruling it out removes the need for a recovery or sweeper job, and the "stuck in PENDING" failure mode cannot occur.

### D7. The database enforces invariants, not just the Go code

State-machine rules, immutability and the double-entry shape are enforced by triggers and constraints (section 4.3). The Go code keeps to them too, for example `UPDATE … WHERE status = 'PENDING'`. A bug, a manual `psql` session or a future second writer still cannot break them.

### D8. Dependency wiring and configuration

- One `pgxpool.Pool` is created in `main.go` and passed down through constructors. The router receives a `TransferService` interface and never sees the pool.
- Settings are read from the environment, then `.env`, then built-in defaults ([internal/config](internal/config/config.go)). The `Makefile` reads the same `.env`.
- The server shuts down gracefully on SIGINT or SIGTERM, with a configurable timeout.
- The HTTP server has read-header, read, write and idle timeouts, all configurable. A slow or stalled client therefore cannot hold a connection open indefinitely. A request cut off by the write timeout may still complete its transfer, and the client's retry with the same key returns the original result.

### D9. Migrations as ordered SQL files

`make migrate` applies each `db/migrations/*.sql` once, in file-name order. It records each file in `schema_migrations` in the same transaction as the file itself. The tests load the same files into an isolated Postgres schema per package ([internal/testdb](internal/testdb/testdb.go)), so the schema under test is the one that ships.

### D10. Behavioural tests against a real Postgres

The service and HTTP tests run against Postgres instead of mocks. The properties that matter here (locking, unique-index races, deferred triggers, rollback) exist only in the database. Handler error mapping is also tested with a fake service and no database.

---

## 4. Schema decisions

The schema is in [0001_init.sql](db/migrations/0001_init.sql), with changes in [0002](db/migrations/0002_no_committed_pending_transfers.sql), [0003](db/migrations/0003_transaction_failure_reason.sql), [0004](db/migrations/0004_balance_limit_failure_reason.sql), [0005](db/migrations/0005_ledger_append_only.sql), [0006](db/migrations/0006_account_status_currency_checks.sql) and [0007](db/migrations/0007_ledger_entries_account_index.sql).

```mermaid
erDiagram
    customers ||--o{ accounts : owns
    customers ||--o{ customer_bank_accounts : has
    customers ||--o{ idempotency_keys : "scoped to (unused)"
    accounts ||--o{ transactions : "source (with currency)"
    accounts ||--o{ transactions : destination
    transactions ||--o| ledger_transactions : "journaled by"
    ledger_transactions ||--|{ ledger_entries : contains
    accounts ||--o{ ledger_entries : "posted to"
    transactions ||--o| idempotency_keys : "(unused)"
```

### 4.1 Naming compared with the brief

| Brief | This schema | Note |
|---|---|---|
| `wallets` | `accounts` | Plus `customers` as the owner. One wallet per customer per currency. |
| `transfers` | `transactions` | Holds the idempotency key, status and failure reason. |
| `ledger_entries` | `ledger_transactions` + `ledger_entries` | A journal header per transfer, with the entries under it. |
| `idempotency_records` | `idempotency_keys` | Created, but **not used** by the code (see 7.3). |

### 4.2 Tables

**`customers`, `customer_bank_accounts`.** Owner data. Email and phone are unique when present. Bank accounts store only the last four digits. Neither table is used by the transfer flow. They give wallets an owner and leave room for later features.

**`accounts`** (the wallets)

| Column | Decision |
|---|---|
| `account_id uuid PK` | UUIDs, not sequential ids: they don't leak volume and can be generated in the application. |
| `balance bigint NOT NULL DEFAULT 0 CHECK (balance >= 0)` | Integer minor units, so no floating-point rounding. The `CHECK` is a database backstop against overdraft. |
| `currency char(3) CHECK (currency ~ '^[A-Z]{3}$')` | Each wallet has one currency, in ISO-4217 format. The check was added in 0006. |
| `status varchar(20) DEFAULT 'ACTIVE' CHECK (status IN ('ACTIVE','FROZEN','CLOSED'))` | Only `ACTIVE` wallets can send or receive. The check was added in 0006. Before it, any string could be stored. |
| `UNIQUE (customer_id, currency)` | One wallet per customer per currency. |
| `UNIQUE (account_id, currency)` | Redundant as a key, but needed as the target of the composite foreign key from `transactions`. |

**`transactions`** (the transfers)

| Column / constraint | Decision |
|---|---|
| `transaction_id uuid PK` | Generated in Go. |
| `source_account_id`, `destination_account_id` | Both are foreign keys, so a transfer cannot reference a missing wallet. |
| `FOREIGN KEY (source_account_id, currency) REFERENCES accounts (account_id, currency)` | A transfer is always in the **source** wallet's currency, and the database guarantees it. The destination is not keyed this way on purpose, so that a currency mismatch can be recorded as `FAILED` instead of failing the insert. |
| `amount bigint CHECK (amount > 0)` | No zero or negative transfers. |
| `currency CHECK (currency ~ '^[A-Z]{3}$')` | ISO-4217 format. |
| `status CHECK (status IN ('PENDING','PROCESSED','FAILED'))` | The three states from the brief. |
| `idempotency_key varchar(255) NOT NULL UNIQUE CHECK (btrim(idempotency_key) <> '')` | The deduplication guarantee (D4). The unique constraint is also the index that the key lookup uses. |
| `CHECK (source_account_id <> destination_account_id)` | No self-transfers. |
| `failure_reason varchar(40)` (0003, codes extended in 0004) | `CHECK ((status = 'FAILED') = (failure_reason IS NOT NULL) AND failure_reason IN (…))`. A reason is present if and only if the transfer failed, and it must be a known code: `ACCOUNT_NOT_ACTIVE`, `BALANCE_LIMIT_EXCEEDED`, `CURRENCY_MISMATCH` or `INSUFFICIENT_FUNDS`. Added `NOT VALID` so that rows which failed before 0003 (with no reason) are not re-checked. Every new or updated row is checked. |

**`ledger_transactions`** (journal header)

- `transaction_id UNIQUE REFERENCES transactions`. A transfer has at most one journal, and a journal cannot exist without a transfer.
- **Why a header table?** The brief's flat `ledger_entries` table would also work. A header groups the entries of one business event. It leaves room for multi-leg postings later, such as a fee leg, without changing what a transfer is. It also gives the commit-time check one join path.

**`ledger_entries`**

- `entry_type CHECK IN ('DEBIT','CREDIT')`, `amount CHECK (> 0)`, `currency`, and foreign keys to the header and the wallet.
- Amounts are always positive, and the direction is given by `entry_type`. Signed amounts were not used, so a sign error cannot turn a debit into a credit.
- Indexes:
  - `ledger_entries(ledger_transaction_id)`, used by the commit-time ledger check and by `ListEntriesByLedgerTransactionID`.
  - `ledger_entries(account_id, created_at DESC)` (0007), used by a wallet's history (`ListEntriesByAccountID`). It matches both the filter and the newest-first order, so the latest entries are read straight from the index with no sort. It also serves the `account_id` foreign key.

**`idempotency_keys`.** Designed for a more general approach: a key per customer, a `request_hash` and a saved `response_status` and `response_body`. It is in the schema and the seed data, but the service does not read or write it. The unique key on `transactions` is what gives the guarantee.

### 4.3 Triggers (invariants enforced by the database)

| Trigger | When | Enforces |
|---|---|---|
| `transactions_guard` (0001, replaced in 0003) | `BEFORE INSERT OR UPDATE OR DELETE` on `transactions` | A transfer must be created `PENDING`. Only a `PENDING` transfer can change. Only `status` and `failure_reason` can change. Transfers can never be deleted. Together these make `PROCESSED` and `FAILED` final. |
| `transactions_check_ledger` (0001) | Deferred constraint trigger, `AFTER UPDATE OF status`, runs at `COMMIT` | A `PROCESSED` transfer has exactly two entries: one DEBIT of the source and one CREDIT of the destination, both for the transfer's amount and currency. A `FAILED` transfer has no ledger. |
| `transactions_check_not_pending` (0002) | Deferred constraint trigger, `AFTER INSERT`, runs at `COMMIT` | No transfer is committed while still `PENDING` (D6). It re-reads the row, because `NEW` is the row as inserted, which is always `PENDING`. |
| `ledger_transactions_guard`, `ledger_entries_guard` (0005) | `BEFORE INSERT OR UPDATE OR DELETE` on each ledger table | The ledger is append-only. Ledger rows can never be updated or deleted. A row can be inserted only while its transfer is `PENDING`, which is only inside the transaction that creates it. After commit, no entry can be added to a `PROCESSED` transfer and no ledger can be given to a `FAILED` one. Without this, `transactions_check_ledger` checks the entries only when the status changes. |

**Why deferred:** the ledger rows are written *after* the status row exists. The checks must see the finished transaction, not each statement on its own.

### 4.4 Types and units

- Money is `bigint` minor units in the database and `uint64` in Go. Using `uint64` makes a negative amount fail at JSON decoding. `uint64` goes higher than `bigint`, so the service rejects amounts above `math.MaxInt64` and transfers that would take a balance past it (see 7.4).
- Timestamps are `timestamptz DEFAULT now()`. Inside a transaction, `now()` is the transaction's start time, so both entries of a transfer have the same `created_at`.

---

## 5. Behaviour under retries, duplicates and concurrency

### 5.1 Idempotency scenarios

| Scenario | What happens | Covered by |
|---|---|---|
| Same request sent twice, one after the other | The second request takes the fast path and gets the stored transfer. No money moves. HTTP body and status are identical. | `RetryReturnsOriginalResultWithoutTransferringAgain`, `PostTransfers_RetryReturnsOriginalResponse` |
| First request commits, response is lost, client retries | The same as above: the key and the effect committed together. | Same tests |
| 20 identical requests at the same time | Each waits on the account locks. The first commits, and the others hit the unique index and return the winner's result. One transfer. | `ConcurrentDuplicatesExecuteOnce` |
| Retry of a failed transfer after the wallet is topped up | Still fails with the original `INSUFFICIENT_FUNDS` error. No money moves. | `RetryOfFailedTransferStaysFailed` |
| Same key, different amount or wallets | `ErrIdempotencyKeyReused` (422). | `KeyReusedForDifferentTransferIsRejected` |
| Crash or connection loss mid-transfer | Rollback. Nothing is stored under the key, so a retry runs from the start. | `IsAtomicWhenAStepFailsMidway` |
| Unknown wallet | 404 and nothing recorded. A retry runs again and gets 404, or succeeds if the wallet has since been created. | `RejectedTransfersHaveNoSideEffects` |

### 5.2 Concurrency scenarios

| Scenario | Mechanism | Covered by |
|---|---|---|
| Two debits of the same wallet at once | `FOR UPDATE` on the source row. The second waits, then sees the reduced balance. | `NoDoubleSpending`: 50 × 100 from 1000 gives exactly 10 successes and a balance of 0 |
| A→B and B→A at once | Locks are taken in `account_id` order, so there is no deadlock. | `OppositeDirectionTransfersDoNotDeadlock` |
| A wallet's lock is held too long | `lock_timeout` ends the wait. 503, nothing saved, and a retry with the same key succeeds once the lock is free. | `TestTimeout_LockWaitIsCutShortAndRetrySucceeds` |
| A statement runs too long | `statement_timeout` cancels it, and the whole transfer rolls back. | `TestTimeout_SlowStatementIsCancelledAndRetrySucceeds` |
| A transaction holding a lock stalls | `idle_in_transaction_session_timeout`: Postgres ends that session and releases its locks. | `TestTimeout_StalledTransactionReleasesItsLocks` |
| Many random transfers among many wallets | Locking plus atomic commit. Afterwards, debits equal credits, every balance equals its starting balance plus the ledger, and total money is unchanged. | `StaysConsistentUnderConcurrentRandomTransfers` (200 transfers) |

---

## 6. Trade-offs

| Decision | Benefit | Cost |
|---|---|---|
| Pessimistic `FOR UPDATE` locks | Simple, correct, no retry loop, no serialization failures | A hot wallet serialises all its transfers. Each waiter holds a pool connection (max 20 by default). Waits are capped by `lock_timeout` (3s), so under heavy contention some clients get 503 and must retry. |
| Stored balance, not derived | Balance check is one row read, and the time under lock stays short | Two sources of truth. `balance = opening + Σledger` is checked by tests, not by the database. |
| Idempotency key on `transactions` (no separate table) | Key and effect commit in the same row, with nothing to reconcile | Key-reuse detection compares only source, destination and amount, not a full request hash. The key is global, not per customer, so two clients choosing the same key collide. |
| Claim the key *after* locking the accounts | One transaction holds both locks and the claim. An unknown wallet leaves no record. | Concurrent duplicates queue on the account locks before they discover the duplicate. Unknown-wallet requests are not deduplicated. |
| Record rule failures as `FAILED` | Exactly-once holds even for failures | A failed key is used up. The client must use a new key to try again after a top-up. |
| `PENDING` never committed | No stuck transfers, no recovery job | The design cannot support async or external settlement, such as a bank payout, without revisiting 0002. |
| Invariants in triggers | Correct even when the data is changed outside the application | Logic is split between Go and PL/pgSQL. The triggers cost a little at commit. The `to_jsonb(NEW) - …` comparison must be updated whenever a mutable column is added (0003 had to replace the function). |
| `ledger_transactions` header table | Groups the entries of one event and allows multi-leg postings later | One more table and one more join than the brief's flat model. |
| `uint64` amounts in Go | Negative amounts fail at JSON decoding | Its range differs from `bigint`, so the service must check the upper bound itself (`maxAmount`). |
| snake_case API matching the database columns | One name per concept from the HTTP request down to the column | Clients written against the brief's camelCase example (`idempotencyKey`, `fromWalletId`, `toWalletId`) get 400. |
| Tests need a real Postgres | They test the properties that matter (locks, unique races, triggers) | No fast unit tier for the service. If the database cannot be reached, every test package fails, including the fake-service handler tests. |

---

## 7. Gaps against ASSIGNMENT.md

Each gap was checked against the code. Items marked **(verified)** were reproduced by sending the request to the running router against the test database.

### 7.1 Summary by requirement

| ASSIGNMENT.md requirement | Status | Gap |
|---|---|---|
| 1. `POST /transfers`, idempotent, atomic | ✅ Met | API field names and id format differ from the brief (7.2). The response has no transfer id (7.2). |
| 2. Wallet balances correct under concurrency | ✅ Met | Opening balances are not in the ledger (7.3). |
| 3. Double-entry ledger, always balances | ✅ Met | The ledger is append-only (0005). Nothing in the database ties `balance` to the ledger (7.3). |
| 4. `PENDING → PROCESSED / FAILED`, safe under retries | ✅ Met | None. The database enforces the transitions. |
| 5. Concurrency safety, strategy justified | ✅ Met | None. Lock waits and statements are bounded by Postgres timeouts. |
| 6. PostgreSQL persistence, suggested tables | ✅ Met | `idempotency_keys` exists but is unused. There are no indexes for a transfer-history query (7.3). |
| Architecture: handler / service / repository / **domain models** | ⚠️ Partial | No real domain layer. The service depends on a concrete pool (7.6). |
| Idempotency: storage, detection, original result, no duplicate side effects | ✅ Met | Keys are not scoped per client. The edge-case inputs that returned 500 are fixed (7.4). |
| Distributed-system thinking: retries, network failures, partial execution | ✅ Mostly met | Deadlock and serialization errors are not mapped and surface as 500. Waiting for a free pool connection is not bounded (7.5). |
| Testing: execution, idempotency, ledger, failures, concurrency | ✅ Met | Small gaps in edge-case coverage (7.7). |
| Documentation-first workflow | ⚠️ Partial | Before this document there was no design note or solution README (7.8). |
| Submission: PR with schema, idempotency, concurrency, trade-offs | ⚠️ Pending | The branch has one commit, `Solution`. The PR description still has to be written; sections 3 to 6 above can be used for it (7.8). |
| AI usage: tool, how it is used, **full transcript** | ⚠️ Partial | [transcripts/SUMMARY.md](transcripts/SUMMARY.md) is a summary. The raw `.jsonl` transcripts are not in the repo (7.8). |
| Optional: balance API, history API, logging, metrics | ❌ Not done | Only Gin's default request logger (7.9). |

### 7.2 API contract

- **Field names.** The brief's example uses camelCase: `idempotencyKey`, `fromWalletId`, `toWalletId`. The API uses `idempotency_key`, `source_account_id`, `destination_account_id`. **(verified)** The brief's body returns 400, with an error listing all three fields as missing.
- **Wallet id format.** The brief uses ids like `"wallet_1"`. This API requires UUIDs, so `"wallet_1"` returns 400.
- **The response does not include the transfer id**, `created_at`, or currency. A client cannot refer to the transfer later, and with no `GET` endpoint there is nothing to refer to it with anyway.
- **Error bodies leak internals.** On a binding failure the raw validator message is returned, for example `Key: 'TransferRequest.IdempotencyKey' Error:Field validation…`. It exposes Go struct names, and there is no machine-readable error code.
- **Status codes are inconsistent.** A currency mismatch returns 400, but it is a business-rule failure recorded as `FAILED`, like insufficient funds, which returns 422. Key reuse returns 422, where many APIs use 409 Conflict.

### 7.3 Schema and data integrity

- **Nothing in the database ties `accounts.balance` to the ledger.** `UPDATE accounts SET balance = …` succeeds without any ledger entry. The test helper `setBalance` does exactly this. The invariant `balance = opening + credits − debits` is checked only in tests.
- **Opening balances are not in the ledger.** Wallets are created with a balance directly (seed data: Rs 50,000 each), with no funding entry. Balances therefore cannot be rebuilt from the ledger alone, and there is no top-up or deposit flow that goes through it.
- **Missing indexes:** `transactions(source_account_id)` and `transactions(destination_account_id)`. They are needed for a transfer-history API, and for checking foreign keys when an account is deleted. The wallet ledger history index was added in 0007.
- **`idempotency_keys` is unused.** It is seeded with `response_status = 200`, which does not match the API (201). Either remove it or use it (per-customer keys and a full request hash).
- **No per-client key scope.** `transactions.idempotency_key` is globally unique. Two clients that pick the same key collide, and the second gets `ErrIdempotencyKeyReused` or, worse, the first client's result if the request bodies happen to match. There is no authentication to scope keys by.

### 7.4 Input validation: cases that returned 500 (fixed)

These inputs used to reach Postgres and fail there with a 500. Each one was reproduced against the running router before the fix and checked again after it.

| Input | Before | Now | How |
|---|---|---|---|
| `"idempotency_key": "   "` (blank or only whitespace) | 500: failed the `btrim(...) <> ''` `CHECK` | 400 `ErrMissingIdempotencyKey` | `validateRequest` trims before the empty check. |
| Key longer than 255 characters | 500: `varchar(255)` overflow | 400 `ErrIdempotencyKeyTooLong` | Counted in characters (`utf8.RuneCountInString`), like `varchar`, so 255 multi-byte characters are still accepted. |
| Key containing a control character, such as `\u0000` | 500: Postgres cannot store NUL in text | 400 `ErrInvalidIdempotencyKey` | Found while checking the fix. Any `unicode.IsControl` character is rejected. |
| `"amount": 18446744073709551615` (above `math.MaxInt64`) | 500: pgx could not encode it as `bigint` | 400 `ErrAmountTooLarge` | `maxAmount = math.MaxInt64` in [constants.go](internal/wallet/transaction/constants.go). |
| Destination balance + amount > `math.MaxInt64` | 500 | 422 `ErrBalanceLimitExceeded`, transfer recorded as `FAILED` | Checked in `checkTransfer` under the row lock. It happens after the key is claimed, so it is stored with reason `BALANCE_LIMIT_EXCEEDED` (migration [0004](db/migrations/0004_balance_limit_failure_reason.sql)) and a retry gets the same 422. |

The request checks live in the service (`validateRequest` in [transactions.go](internal/wallet/transaction/transactions.go)), next to the existing key and amount checks, so they hold for any caller and not only for HTTP. The handler maps the new errors to 400 or 422. The service and router tests cover each case, along with the 255-character boundary.

### 7.5 Operational robustness

- **Waiting for a pool connection is not bounded.** Database lock waits and statements are now capped by `DB_*_TIMEOUT` (D2). However, when all pool connections are in use (20 by default), a new request waits for one, limited only by its request context. A deadline on `pool.Begin` would bound this.
- **Some transient database errors surface as 500.** Timeouts now return 503 with `Retry-After`. A deadlock (`40P01`), which lock ordering prevents, a serialization failure (`40001`) or a connection reset still returns a generic 500. A retry is safe because of idempotency, but the client is not told to retry. None of these is retried inside the service; that is deliberate, because a server-side retry would keep the wallet contended longer.
- **The default `DATABASE_URL` in [constants.go](internal/config/constants.go) contains a local username**, so the default is tied to one developer's machine.
- **CI is not set up for this project.** [ci.yml](.github/workflows/ci.yml) pins Go 1.24, while `go.mod` requires 1.25. It does not start a Postgres service, which every test package needs. The `LINT_CMD`, `FORMAT_CHECK_CMD` and `TEST_CMD` variables are not defined in the repo.

### 7.6 Architecture

- **The domain model layer is thin.** The brief asks for "domain models: entities, state transitions, validation rules". [internal/models](internal/models/models.go) holds only transport DTOs. Entities are the persistence structs in `wallet-persistance-db`. State transitions live in SQL (`WHERE status = 'PENDING'`) and triggers. Business rules are in the service (`checkTransfer`). There is no `Transfer` type with transition methods such as `MarkProcessed()` or `MarkFailed(reason)`.
- **The service depends on `*pgxpool.Pool` directly**, not on an interface for "begin a transaction and give me a Store". As a result the service cannot be unit-tested without Postgres.
- **Unused store methods, kept on purpose:** `Accounts.Create`, `Accounts.GetByID`, `Accounts.UpdateStatus`, `ListByCustomerID`, `Transactions.GetByID`, `GetLedgerTransactionByTransactionID`, `ListEntriesByLedgerTransactionID` and `ListEntriesByAccountID`. Nothing calls them yet. They are the read API that the optional balance and history endpoints would use, and 0007 indexes `ListEntriesByAccountID`. They have no tests. The real dead code is gone: the `internal/wallet/account` stub, `models.Idempotency`, `models.WalletCustomer`, and the placeholder comments in `models.go`.
- **Naming:** the package directory is spelled `wallet-persistance-db`, which should be `persistence`. The module path is `wallet-transfer-app/version1`.

### 7.7 Testing

- With no database, every test in `internal/router` fails, the fake-service handler tests included, because `TestMain` exits. This is deliberate: a missing database is reported, never skipped. An unused skip path, which assumed the database was optional, was removed.
- Some trigger invariants have no direct test: inserting a transfer that is not `PENDING`, deleting a transfer, and committing `PENDING`. The others are covered:
  - `FinalStatesCannotChange` covers the state machine.
  - `TestLedger_IsAppendOnlyAfterCommit` covers the ledger guard (0005).
  - `TestLedger_UnbalancedTransferCannotCommit` covers the commit-time ledger check (`transactions_check_ledger`). It tries 11 unbalanced ledgers: mismatched legs, legs that match each other but not the transfer, a missing leg, an extra leg, the wrong wallets, the wrong currency, and a `FAILED` transfer with a ledger. Each must be rejected with SQLSTATE 23514. With the trigger removed, all 11 commit and the test fails.
- There are no repository-level tests and no unit tests of the service against fakes.

### 7.8 Process and submission

- **Commit history:** a single commit called `Solution` on `solution/saisurya`. [evaluation_guide.md](evaluation_guide.md) §6 looks for topical commits with clear messages.
- **No solution README** explaining how to run and test the service. The usage notes are in the `Makefile` header comments only. Section 9 below covers this.
- **AI transcript:** the brief asks for the full session transcript, in the repo or by email. The repo holds only a summary, and it notes that the raw `.jsonl` files are outside the repository.

### 7.9 Optional enhancements (not required)

| Enhancement | Status |
|---|---|
| Wallet balance API (`GET /wallets/{id}`) | Not implemented. `AccountStore.GetByID` already exists. |
| Transfer history API | Not implemented. `ListEntriesByAccountID` exists, and 0007 indexes it. |
| Observability / logging | Gin's default request logger only. There is no structured logging, request id, or log line for business failures. |
| Metrics | None, for example transfer outcome counts, lock-wait latency, or pool saturation. |
| Retry-safe workflows | Idempotency makes client retries safe. There is no server-side retry of transient database errors. |

---

## 8. Testing

All tests pass with `go test -race -count=1 ./...` against a local Postgres. [TEST_REPORT.md](TEST_REPORT.md) has the latest run: the date and time, the environment, every test and subtest with its result, and any errors found. `make test-report` reruns the suite and rewrites it. [cmd/test-report](cmd/test-report/main.go) builds it from `go test -json` output. When tests fail, the report is still written with each failure's output, and the target fails. [transcripts/SUMMARY.md §4](transcripts/SUMMARY.md) has a breakdown of the original 22 test functions. Tests added since:

- input validation: `TestIdempotency_InvalidKeyIsRejected`, `TestIdempotency_LongestKeyIsAccepted`, `TestTransferState_BalanceLimitEndsFailed`
- database invariants ([schema_test.go](internal/wallet/transaction/schema_test.go)): `TestLedger_IsAppendOnlyAfterCommit`, `TestLedger_UnbalancedTransferCannotCommit`, `TestWallet_StatusAndCurrencyMustBeValid`
- settings ([config_test.go](internal/config/config_test.go)): HTTP and database timeout defaults, environment values and invalid values
- database timeouts ([timeouts_test.go](internal/wallet/transaction/timeouts_test.go), [postgres_test.go](internal/database/postgres_test.go), [errors_test.go](internal/wallet-persistance-db/errors_test.go)): a busy wallet's lock wait, a slow statement and a stalled lock holder; that the app's pool really sets the three timeouts; and which Postgres errors count as timeouts
- `TestMakeTransfer_BusyAsksClientToRetry`: 503 with `Retry-After: 1`

| Suite | Runs against | Focus |
|---|---|---|
| [transfer_test.go](internal/wallet/transaction/transfer_test.go) | Real Postgres | Execution, atomicity, ledger invariants, idempotency (sequential, concurrent, failed, reused key), state machine, double-spend, deadlock |
| [router_test.go](internal/router/router_test.go) | Real Postgres | HTTP contract: 201 on success, identical retry response, 400 on invalid input |
| [schema_test.go](internal/wallet/transaction/schema_test.go) | Real Postgres | Invariants the database enforces by itself, whoever writes to it |
| [handler_test.go](internal/router/handler_test.go) | Fake service | Error → status mapping, internal errors hidden, request/response passthrough |

**Test isolation.** `testdb.Open(name)` drops and recreates a Postgres schema per test package and loads every migration into it. `go test ./...` runs packages in parallel, and each package uses its own schema. `testdb.Reset` truncates the tables before each test.

**Ledger invariant helper.** `requireLedgerConsistent` ([main_test.go](internal/wallet/transaction/main_test.go)) checks four things over the whole database:

- Each transfer has exactly one matching DEBIT and one matching CREDIT.
- Only transfers that moved money have a journal.
- Total debits equal total credits.
- Each wallet's balance equals its starting balance plus credits minus debits.

---

## 9. Running the service

Requires Go 1.25+ and a local PostgreSQL. `psql` must be on the `PATH`.

```bash
make run        # create wallet_db if missing, apply new migrations + seed, start on :8080
make test       # create wallet_test if missing, then go test -count=1 ./...
make test-report  # the same tests with -race, then rewrite TEST_REPORT.md
make db-reset   # drop and rebuild wallet_db from migrations + seed
go test -race -count=1 ./...   # with the race detector (wallet_test must exist)
```

Settings come from the environment, then `.env`, then defaults. [.env.example](.env.example) lists them all, and `cp .env.example .env` gives a working local setup. A variable set in the environment, even to an empty string, wins over `.env`; an empty value then falls back to the default.

| Variable | Default |
|---|---|
| `DATABASE_URL` | `postgres://<user>@localhost:5432/wallet_db?sslmode=disable` |
| `TEST_DATABASE_URL` | `postgres://localhost:5432/wallet_test?sslmode=disable` |
| `SERVER_ADDR` | `:8080` |
| `SHUTDOWN_TIMEOUT` | `10s` |
| `HTTP_READ_HEADER_TIMEOUT` / `HTTP_READ_TIMEOUT` | `5s` / `10s` |
| `HTTP_WRITE_TIMEOUT` / `HTTP_IDLE_TIMEOUT` | `30s` / `60s` |
| `DB_MAX_CONNS` / `DB_MIN_CONNS` | `20` / `2` |
| `DB_MAX_CONN_LIFETIME` | `1h` |
| `DB_LOCK_TIMEOUT` / `DB_STATEMENT_TIMEOUT` | `3s` / `5s` |
| `DB_IDLE_IN_TRANSACTION_TIMEOUT` | `10s` |

Example against the seed data (customer 1 pays customer 2 Rs 100):

```bash
curl -s -X POST localhost:8080/transfers -H 'Content-Type: application/json' -d '{
  "idempotency_key": "demo-1",
  "source_account_id": "01a23da9-a8bf-724e-b3ba-30a3392bc201",
  "destination_account_id": "01a23da9-a8bf-7962-ab07-ce39d866ac3c",
  "amount": 10000
}'
```

Sending the same command again returns the same body, and no money moves.
