# Wallet Transfer Service: Design

## 1. Scope
The service moves money between existing wallets and records every successful
movement in a double-entry ledger. It guarantees that a transfer runs at most once
per idempotency key and that no wallet balance goes negative. It does not manage
users, authentication, wallet creation, deposits, withdrawals, currency conversion,
or payment providers. Wallets are identified by ID only. Ownership is handled
upstream and is not modeled here.

## 2. Assumptions
- Amounts are integers in minor units, because floats cannot represent money exactly.
- Balances never go negative, because an overdraft is a business decision outside this scope.
- One currency only, because FX would add rates and conversion rules.
- Self-transfers are rejected, because they have no economic effect.
- Wallets exist before a transfer runs, because wallet onboarding is another system's job.
- Idempotency keys are global, because per-client scoping adds a dimension the assignment does not need.

## 3. Architecture
Handler (HTTP decoding and status mapping) calls the Service (transaction, idempotency,
workflow). The Service uses Repositories (SQL only) and Domain types (Wallet, Transfer,
rules). Domain has no database or HTTP imports, so it can be unit tested alone.

## 4. API contract
`POST /transfers` with `idempotencyKey`, `fromWalletId`, `toWalletId`, `amount`.
- 201: transfer processed, body contains transfer ID and status PROCESSED.
- 402: insufficient funds. The transfer is recorded as FAILED, and the response is stored for replay.
- 422: same key reused with a different body.
- 400: invalid input (missing fields, non-positive amount, from == to).
- 404: A wallet ID does not exist. The transaction rolls back and nothing is stored, so a retry is evaluated fresh.
A repeated key with the same body returns the status and body stored with the original response.

## 5. Data model
- `wallets(wallet_id PK, balance BIGINT CHECK (balance >= 0), created_at)`
  The CHECK is the backstop against negative balances even if code has a bug.

- `idempotency_records(idempotent_key PK, request_hash, response_status, response_body JSONB,
  transfer_id NULL FK -> transfers.transfer_id, created_at)`
  The primary key on key guarantees one record per key. transfer_id and response_status
  are NULL until the transfer is completed.

- `transfers(transfer_id PK (identity), from_wallet_id FK, to_wallet_id FK,
  amount BIGINT CHECK (amount > 0), transfer_status CHECK IN (PENDING, PROCESSED, FAILED),
  failure_reason NULL, created_at, CHECK (from_wallet_id <> to_wallet_id))`

- `ledger_entries(ledger_id PK, transfer_id FK NOT NULL, wallet_id FK NOT NULL,
  entry_type CHECK IN (DEBIT, CREDIT), amount BIGINT CHECK (amount > 0),
  UNIQUE (transfer_id, entry_type))`

## 6. Transfer flow (one transaction)
1. Validate and hash. Validate the input against the rules in Section 4. Invalid input returns 400 before any database access. Compute the request hash over amount, fromWalletId, and toWalletId in canonical form. The idempotency key is excluded because it is the lookup key.
2. Begin the transaction and claim the key. Start the transaction, then insert into `idempotency_records` with the key, the hash, and `transfer_id` NULL. If another transaction has already inserted this key and has not yet finished, the insert waits on the unique index until that transaction commits or rolls back. Then one of two things happens:
   * The other transaction committed: the insert fails with a unique violation. Postgres marks this transaction as aborted and refuses further queries, so roll back, start a new transaction, and read the stored record. If the hash matches, return the stored response. If the hash differs, return 422 and change nothing.
   * The other transaction rolled back: the key no longer exi
3. Lock the wallets. Run SELECT wallet_id, balance FROM wallets WHERE wallet_id IN ($1, $2) ORDER BY wallet_id FOR UPDATE. Locking in ascending ID order prevents deadlock when A→B and B→A run at the same time, but only if every code path uses the same order. If fewer than two rows come back, roll back and return 404. Because the claim is rolled back too, nothing is stored and a retry is evaluated fresh.
4. Check the balance. Read the source balance under the lock. If it is less than the amount, insert the transfer with status FAILED and failure_reason = INSUFFICIENT_FUNDS, then go to step 6. No balances or ledger rows change.
5. Process the transfer. Otherwise, insert the transfer with status PROCESSED, update wallets.balance for both wallets (debit the source, credit the destination), and insert one DEBIT row and one CREDIT row into ledger_entries.
6. Store the response. Update the idempotency record with transfer_id, the response status, and the response body. This happens in the same transaction as the transfer, so a committed transfer always has its response stored.
7. Commit. A business failure (step 4) commits, because the FAILED transfer and its stored 402 are the intended outcome. Only unexpected errors roll back, and a rolled-back transaction leaves no partial state.

## 7. Idempotency

The key is claimed first, inside the same transaction as the transfer. A crash before commit rolls everything back, so no stuck state is left behind.
Two concurrent duplicates: the second insert waits on the unique index until the first transaction finishes. If the first committed, the second insert fails with a unique violation, so the second request rolls back, starts a new transaction, and returns the stored response. If the first rolled back, the second insert succeeds and the second request processes the transfer itself. A lost response is handled because the client retries with the same key and gets the stored response. Failed transfers are replayed too, so a retry does not re-check a balance that may have changed.

## 8. Concurrency
Both wallets are locked with FOR UPDATE in ascending ID order before any balance is read.
Ascending order prevents deadlock when A to B and B to A run together, but only if every
code path uses the same order. Locks, not the isolation level, prevent double spend:
the second transfer waits on the lock and reads the balance after the first commits.
Tests: many concurrent debits on one wallet never overdraw; opposite-direction transfers
finish without deadlock.

## 9. Failure modes
| Scenario | What happens | What prevents it |
|---|---|---|
| Duplicate request, sequential | Stored response replayed | Unique key on idempotency_records |
| Duplicate request, concurrent | One transfer; second gets replay | Unique index plus rollback and re-read |
| Crash mid-transfer | Whole transaction rolled back | Single transaction |
| Response lost after commit | Client retries, gets stored response | Stored response in same transaction |
| Insufficient funds | FAILED recorded, 402 replayed, no ledger rows | Check under lock, commit |
| Same key, different body | 422 | Request hash comparison |
| Database unavailable | Request fails, nothing committed | Transaction rollback |

## 10. Testing strategy
- Domain unit tests: debit, credit, state transitions, validation.
- Integration tests against real Postgres: duplicate key replay, same key with different
  payload (422), insufficient funds (FAILED, balances unchanged, no ledger rows),
  balanced ledger, concurrent debits never overdraw, concurrent duplicates processed once,
  opposite-direction transfers without deadlock, rollback leaves no partial state.
- Verify tests fail when FOR UPDATE or the unique constraint is removed.

## 11. Tradeoffs and open questions
- Idempotency keys never expire. A retention policy is a production concern.
- No outbox or events. The assignment does not require downstream notifications.
- PENDING is visible only inside the transaction, so it is kept for clarity and audit
  of the workflow, not for cross-request visibility.
- Single database, no sharding. Cross-shard transfers would need sagas or two-phase commit.
- 402 is used for insufficient funds. 422 is used for key reuse with a different body.