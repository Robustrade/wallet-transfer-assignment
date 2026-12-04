# Wallet transfers and retries

A client sends `POST /transfers` with four JSON fields. The `idempotencyKey` identifies one transfer attempt. It and the two wallet IDs are case-sensitive and accept 1 to 128 visible ASCII characters. The `fromWalletId` and `toWalletId` must identify different wallets. Both wallets use the same currency. The `amount` is a positive integer in minor units and must fit in a signed 64-bit integer. If validation fails, the client gets HTTP 400 and can correct the request using the same key.

## What commits together

Each request runs one PostgreSQL transaction at READ COMMITTED. It first claims the key with `INSERT ... ON CONFLICT (request_key) DO NOTHING`, which inserts a `PENDING` transfer. If another request holds the same key uncommitted, the claim waits for it. When the claim finds the key already taken, the service reads the committed transfer and replays it, without locking either wallet.

A request that owns its key locks both wallet rows in one `SELECT ... ORDER BY id FOR UPDATE`. The ids use the `"C"` collation, so every machine sorts them the same way. Transfers between unrelated wallets touch different rows and don't wait for each other. Two transfers on the same wallet queue on its row lock, and the second one sees the balance the first one left. Because every transfer locks the lower id first, A to B racing B to A can't deadlock.

On success the transaction updates both balances, writes one debit and one credit for the same amount, and marks the transfer `PROCESSED`. The service marks a rejected transfer `FAILED` with a reason, and it has no ledger entries. Everything commits together, and the service answers only after the commit succeeds.

## What the client gets on retry

The transfer row keeps its unique key indefinitely. Sending the same key, wallet IDs and amount returns the original HTTP status and body. For example, if a debit failed for insufficient funds yesterday, retrying it after a deposit still returns that failure. To make a new attempt, send a new key.

| Outcome | HTTP status | Client action |
| --- | --- | --- |
| Transfer processed | 201 | Keep the transfer ID. If the response was lost, repeat the request to recover it. |
| Unknown wallet | 404 | Check both IDs before making a new attempt. |
| Insufficient funds or destination balance overflow | 422 | Read the error code before making a new attempt. |
| Existing key with different valid transfer details | 409 | Use the original fields to retrieve the result. |
| Database busy or connection lost | 503 | Retry the same request with the same key. |

A wait of more than 2 seconds on a key or a wallet returns 503 (`lock_timeout`). So does a lost connection, including one lost while PostgreSQL acknowledges the commit. In that case the service doesn't know whether the transfer committed. A retry with the same key settles it. It either replays the committed result or runs the transfer fresh. If a client disappears mid-transaction without closing its connection, PostgreSQL ends that transaction after 10 seconds and frees its locks.

The HTTP handler logs the status and transfer ID when available. Unexpected database errors return HTTP 500 and leave a traceback in the service log. Each test runs in its own PostgreSQL schema. The tests cover concurrent duplicates and debits, opposite-direction transfers, a lost commit acknowledgement, a backend killed mid-transaction, and a process that exits before or after commit.

## Database integrity

Triggers refuse any change to a finished transfer, any edit or deletion of a ledger entry, and any `TRUNCATE`. A deferred check runs at commit for every inserted or changed transfer. A `PENDING` transfer can never commit, a `PROCESSED` one must have exactly its source debit and destination credit for its amount, and a `FAILED` one must have no entries. Each wallet keeps its opening balance, and `--check` reconciles every wallet against its opening balance plus credits minus debits in one snapshot. No trigger ties wallet balances to the ledger, so only `--check` catches a direct `UPDATE` of a balance.
