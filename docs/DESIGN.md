# Wallet Transfer Service Design

## Problem and contract

The service moves an integer amount in minor currency units between two existing
wallets. `POST /transfers` accepts:

```json
{
  "idempotencyKey": "abc123",
  "fromWalletId": "wallet_1",
  "toWalletId": "wallet_2",
  "amount": 100
}
```

Successful requests return `201 Created`. Replays return the original status and
body. A key reused with a different request returns `409 Conflict`. Business
failures, such as insufficient funds or a missing wallet, produce a durable
`FAILED` transfer and are replayed. Malformed requests fail before a transaction
and do not consume the key.

Supporting `POST /wallets` and `GET /wallets/{id}` endpoints make the service
self-contained for evaluation.

Wallet IDs are limited to 128 UTF-8 bytes and idempotency keys to 255 bytes.
The service validates these limits before opening a database transaction, and
the schema repeats them as integrity constraints.

## Data and invariants

- Money is represented as signed 64-bit integer minor units. Floating point is
  never used.
- Wallet balances are stored for efficient reads and constrained to be
  non-negative.
- Each processed transfer has exactly one `DEBIT` and one `CREDIT` ledger entry.
- Transfer state transitions are only `PENDING -> PROCESSED` or
  `PENDING -> FAILED`.
- Idempotency keys and `(transfer_id, entry_type)` pairs are unique.

The ledger is append-only. Balance updates and ledger writes occur in the same
database transaction, so neither representation can commit without the other.
A deferred constraint trigger also rejects a commit unless a `PROCESSED`
transfer has exactly one matching source debit and destination credit (and a
non-processed transfer has no ledger entries). A separate trigger rejects every
ledger update or deletion.

## Transaction and concurrency strategy

Transfer execution uses one PostgreSQL transaction:

1. Insert the idempotency record with `ON CONFLICT DO NOTHING`.
2. Lock the record with `SELECT ... FOR UPDATE`.
3. If it already contains a response, compare the canonical request hash and
   replay the stored result (or return a conflict).
4. Create a `PENDING` transfer.
5. Lock both wallets using `SELECT ... FOR UPDATE`, always ordered by wallet ID.
6. On success, update both balances, insert debit and credit entries, and move
   the transfer to `PROCESSED`.
7. On a business failure, move the transfer to `FAILED` without ledger entries.
8. Store the exact HTTP response in the idempotency record and commit.

The idempotency-row lock serializes duplicate requests across all service
instances. Wallet row locks serialize transfers touching the same wallet.
Ordering wallet locks prevents deadlocks for opposite-direction transfers.
The balance constraint is a final database-level defense against overspending.

`PENDING` is not externally committed. A process or database failure rolls back
the entire attempt, including the idempotency insert, so a retry starts safely.
A response lost after commit is recovered from the durable idempotency record.

## Failure behavior

| Condition | HTTP | Durable transfer | Retry behavior |
|---|---:|---|---|
| Valid transfer | 201 | `PROCESSED` | Original response |
| Insufficient funds | 422 | `FAILED` | Original response |
| Wallet not found | 404 | `FAILED` | Original response |
| Same source and destination | 422 | `FAILED` | Original response |
| Key reused for different payload | 409 | No new transfer | Conflict |
| Malformed/invalid input | 400 | No | May retry corrected request |
| Database unavailable | 503 | Rolled back | Safe to retry |

Unexpected database errors are logged with the request path and error. The API
does not expose database details.

Schema migrations are embedded, recorded in `schema_migrations`, and applied
once inside transactions. A PostgreSQL advisory lock serializes migration work
across service instances during startup.

## Testing strategy

Repository/service integration tests run against a real PostgreSQL container.
They verify successful balance movement and balanced ledger entries, exact
idempotent replay, key/payload conflicts, durable failures, concurrent duplicate
requests, and concurrent debits that must not overspend. Handler tests cover
validation and HTTP mapping. `go test -race ./...`, formatting, and static
analysis are the release checks.

## Tradeoffs

- Stored balances deliberately duplicate ledger-derived balances to make reads
  cheap. The single transaction keeps the two views consistent.
- Synchronous processing is sufficient for this assignment. A production
  service might add an outbox for external events, but no external side effects
  exist here.
- Wallet creation is included only as test/setup support; authentication,
  authorization, currency, and multi-tenant ownership are outside scope.
