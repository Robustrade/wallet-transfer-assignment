# Approach

Document written before implementation, outlining design decisions and trade-offs.

## Problem Understanding

Build a wallet-to-wallet transfer service that guarantees:
- Exactly-once semantics via idempotency keys
- Correct balances under concurrent access
- Double-entry ledger consistency
- Safe state transitions (PENDING → PROCESSED | FAILED)

## Technology Choice

**Java 21 + Spring Boot 3.3 + PostgreSQL** — mature ecosystem for transactional financial services. Spring Data JPA for persistence with explicit pessimistic locking. Flyway for schema migrations. Testcontainers for integration testing against real PostgreSQL.

## Database Design

Three tables: `wallets`, `transfers`, `ledger_entries`.

- **wallets**: stores current balance with `CHECK (balance >= 0)` as a database-level invariant.
- **transfers**: records every transfer attempt. `UNIQUE (idempotency_key)` enforces deduplication at the database level. No FK to wallets — allows recording requests even if wallet validation fails (the idempotency key is consumed for business failures like insufficient funds, but not for invalid wallet references).
- **ledger_entries**: FK to both wallets and transfers. `UNIQUE (transfer_id, type)` ensures exactly one DEBIT and one CREDIT per transfer. Only created for successful transfers.

Amounts stored as `BIGINT` (integer units) to avoid floating-point precision issues.

## Idempotency Strategy

1. On request arrival, check if a transfer with the given `idempotencyKey` exists.
2. If found: validate that request parameters match (same wallets, same amount). Match → replay cached result. Mismatch → 409 Conflict.
3. If not found: create a PENDING transfer. The `UNIQUE` constraint on `idempotency_key` prevents duplicate inserts at the database level.
4. Concurrent duplicate race: if two identical requests pass the check simultaneously, one wins the INSERT and the other gets a `DataIntegrityViolationException`. The controller catches this and retries once — the retry finds the committed transfer and replays it.

Invalid requests (bad wallet ID, validation errors) do NOT consume the idempotency key — the transaction rolls back. Business failures (insufficient funds) DO consume the key — the FAILED transfer is committed and replayed on retry.

## Concurrency Strategy

**Pessimistic locking with ordered lock acquisition:**

1. Both wallets are locked using `SELECT ... FOR UPDATE`.
2. Locks are acquired in **sorted wallet ID order** to prevent deadlocks. Two concurrent transfers involving the same wallets always acquire locks in the same sequence, eliminating circular-wait conditions.
3. The entire transfer — balance check, balance update, ledger entries, status finalization — executes in a single `@Transactional` block.
4. PostgreSQL row-level locks are held until the transaction commits.

This approach is simpler than optimistic locking and provides stronger guarantees for financial operations where correctness is non-negotiable.

## Transfer Lifecycle

```
Request arrives
  → Idempotency check (replay if key exists)
  → Create PENDING transfer
  → Lock wallets (sorted order)
  → Validate balance
      → Insufficient: mark FAILED, commit, return 422
  → Debit source, credit destination
  → Create DEBIT + CREDIT ledger entries
  → Mark PROCESSED, commit, return 200
```

Wallet-not-found: exception thrown → transaction rolls back → key not consumed → client can retry.

## Testing Strategy

Integration tests using Testcontainers (real PostgreSQL, not mocks):
- Happy path: successful transfer, balance verification
- Idempotency: replay, conflict detection, failed-transfer replay
- Validation: self-transfer, invalid amount, missing fields, wallet not found
- Ledger: entry count, debit/credit correctness, global balance invariant
- Concurrency: parallel transfers, overspending prevention, duplicate key races

## Trade-offs

- **No separate idempotency_records table**: the `transfers` table itself serves as the idempotency store, reducing join complexity. The trade-off is that invalid wallet references that consume the key (they don't in this design — wallet not found rolls back) would need a separate table.
- **Pessimistic over optimistic locking**: simpler, correct, but serializes transfers on the same wallet. Acceptable for the stated requirements.
- **No key expiry**: idempotency keys are retained indefinitely. In production, a TTL + cleanup job would be appropriate.
- **Single currency, integer amounts**: sufficient for the assignment scope.
- **No authentication or multi-tenancy**: out of scope.
