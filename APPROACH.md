# Wallet Transfer Service: Understanding and Proposed Approach

Status: initial design recorded before implementation. Rahul subsequently authorized implementation; the implementation is awaiting review.

## Understanding and scope

Build a small Go service exposing `POST /transfers`, backed by PostgreSQL. The essential guarantees are atomic money movement, durable idempotency, safe concurrent debits, balanced double-entry records, and guarded transfer state transitions. The design must remain correct across multiple service processes, retries, and lost responses; an in-memory lock or cache cannot supply these guarantees.

The submission will prioritize correctness, readable layers, and behavioral tests within the assignment's 3–5 hour scope. Wallet creation, authentication, multiple currencies, queues, distributed workflows, and transfer history are outside the proposed scope. Sample wallets will be provisioned through explicit development seed data.

## Proposed contract and assumptions requiring review

- The request contains `idempotencyKey`, `fromWalletId`, `toWalletId`, and `amount`.
- Amount is a positive signed 64-bit integer in minor units of one currency. No floating-point arithmetic. Reject fractional amounts, overflow, blank identifiers, and self-transfers.
- Require an idempotency key for this endpoint. Keys are globally unique in this single-tenant exercise, bounded in length, compared exactly, and retained without expiry. A production multi-tenant service would scope them to the authenticated caller.
- Reject malformed JSON, unknown fields, oversized bodies, and trailing JSON before claiming an idempotency key. Such validation failures do not reserve a key.
- A successful transfer returns `201` with its identifier, wallet identifiers, amount, and `PROCESSED` status. Deterministic response fields are fixed when the transfer completes.
- A duplicate with the same validated transfer fields returns the original stored HTTP status and response body, including business failures. Reusing the key for different fields returns `409` without side effects.
- Proposed business errors: unknown wallet `404`; insufficient funds or destination balance overflow `422`. Return stable machine-readable error codes. Invalid requests return `400`; unexpected database failures return a generic `500`; transient database unavailability or lock timeout returns `503` where identifiable.
- A failed business operation records a `FAILED` transfer and replayable result but moves no money. It produces no ledger entries. Interpret the assignment's two-entry requirement as applying to successful transfers; recording ordinary debit/credit entries for a rejected transfer would misrepresent movement.
- No asynchronous processing: `PENDING` exists only inside the transaction and is finalized before commit. There is no externally visible pending queue requiring recovery workers.

These are proposed choices, not claims that the prompt explicitly defines them. Confirm them before coding.

## Architecture

Use standard-library `net/http`, context propagation, structured logging, and Go's testing tools. Use a PostgreSQL driver such as pgx and explicit SQL; avoid an ORM and unrelated dependencies.

Keep four clear responsibilities: domain types and validation; HTTP decoding and response mapping; service business decisions and orchestration; repository SQL and transaction mechanics. Introduce only the interfaces needed for a meaningful transaction boundary or behavioral tests. Keep database integration tests against PostgreSQL rather than treating mocks as evidence of locking correctness.

## Schema and data integrity

- `wallets`: primary key, non-negative `BIGINT` balance, and an explicit opening balance for seeded funds. Reconcile current balance as opening balance plus credits minus debits; opening funds are not claimed to be transfer-generated ledger entries.
- `transfers`: primary key, source/destination identifiers, positive amount, constrained status (`PENDING`, `PROCESSED`, `FAILED`), timestamps, and optional stable failure code. Guard finalization with `WHERE status = 'PENDING'` and check the affected row count.
- `ledger_entries`: primary key, wallet and transfer foreign keys, constrained entry type, positive amount, and uniqueness on `(transfer_id, type)` to prevent duplicate debit or credit rows. Index wallet history and relevant foreign-key access paths.
- `idempotency_records`: unique key, canonical validated request fields, terminal response status/body, and transfer reference. Persist it in the same transaction as the transfer outcome.

Missing-wallet failures need deliberate modeling: requested wallet identifiers on a failed transfer cannot both require existing wallet rows. Keep request identifiers as historical input on transfers; enforce real wallet references on ledger entries, and validate and lock wallets before successful processing. Document this choice rather than silently weakening ledger foreign keys.

Uniqueness alone only limits each transfer to at most two ledger entries. During schema design, add a deferred constraint trigger that validates the complete ledger at commit: every processed transfer has precisely one debit from its source and one equal credit to its destination; failed transfers have none; no pending transfer can commit. Ensure it covers relevant transfer and ledger mutations. Ordinary checks enforce local invariants; integration tests verify cross-row enforcement and balance reconciliation.

## Transaction and concurrency strategy

Use one PostgreSQL transaction at `READ COMMITTED` for the complete workflow:

1. Insert the idempotency claim using a unique constraint and conflict-safe insert. Compare validated fields rather than raw JSON serialization.
2. A conflicting insert waits for the competing transaction. In a subsequent statement, read the committed result and compare the payload. Replay a match; reject a mismatch. If the competing transaction rolls back, a waiting request can become the owner.
3. Create the transfer as `PENDING`. Lock existing source and destination wallets with `SELECT ... FOR UPDATE`, in deterministic wallet-ID order using separate ordered lock operations.
4. Make business decisions using locked balances. Check both sufficient funds and destination addition overflow before mutation.
5. For success, update both balances, insert matching debit/credit entries, and finalize as `PROCESSED`. For a business rejection, finalize as `FAILED` without balance or ledger writes.
6. Store the terminal response and commit. Send a success or business-failure response only after commit succeeds.

All money-moving SQL must use the same transaction, never a separate pool connection. Always roll back on intermediate errors. Use bounded request and lock timeouts. The database coordinates concurrent processes; deterministic wallet locking reduces deadlocks. Do not add automatic retries initially: clients retry transient failures with the same key.

## Failure and retry behavior

- Before commit: a crash or statement failure rolls back balances, ledger, transfer, and idempotency claim together.
- After commit but before delivery: the next request with the same key returns the stored outcome without executing again.
- Unknown commit outcome: do not claim the transfer failed or create a compensating debit. Return a retryable error and resolve through the same key on a fresh request.
- Recorded business failure: retries reproduce that failure even if the wallet is later funded. A new business attempt requires a new key.
- Lock timeout, deadlock, cancellation, or unavailable database: abort the transaction; expose no internal SQL or credentials. A competing request may already have committed, so retry with the same key.
- Ledger writes and balance updates have no external side effects or network calls inside the transaction.

Exactly-once here means one durable database effect per key and replayable terminal results, not guaranteed network delivery.

## Testing strategy

Follow the assignment's red/implement/refactor discipline. Cover every newly introduced behavior with unit or integration tests and inspect coverage rather than targeting a cosmetic percentage.

Unit and handler tests will cover validation boundaries, domain decisions, permitted state transitions, HTTP response mapping, malformed/oversized requests, and cancellation/error handling where applicable.

Real PostgreSQL integration tests will cover:

- Successful transfer: exact balances, one debit and one credit, equal amounts, and terminal state.
- Sequential duplicates, concurrent duplicates on separate connections, and replay using a fresh service instance.
- Same key with changed source, destination, or amount; conflicting concurrent payloads.
- Insufficient funds, nonexistent wallets, self-transfer, invalid amounts, and destination overflow; no money movement on rejection.
- Concurrent distinct transfers competing for insufficient funds: no negative balance or double spend and correct outcomes.
- Opposing-direction transfers: deterministic locks and conserved total funds.
- A database-induced failure after an intermediate write: all writes and the key claim roll back; retry succeeds once the fault is removed.
- A committed request whose response is discarded: retry returns the same identifier, status, and body with no extra entries.
- Direct invalid ledger/state writes rejected at commit, proving database constraints rather than only application intent.
- Reconciliation of each wallet against opening balance and ledger totals after concurrent workloads.

Use isolated test data, bounded waits, and synchronized goroutines rather than sleep-based race tests. Ensure concurrent tests have multiple actual database connections. Run formatting, vet/lint, unit tests, race detection, and the integration suite with coverage. Integration execution must be explicit and must not silently pass when PostgreSQL is unavailable.

## Operational scope and verification

Provide versioned migrations, a Docker Compose PostgreSQL dependency, optional development seeds, sample requests, and reproducible run/test commands. Keep secrets in environment variables; fail startup on invalid configuration. Configure server/body/database timeouts and graceful shutdown. Log request correlation, transfer outcome, latency, and internal failures without logging full request bodies, credentials, or raw idempotency keys. Avoid introducing a metrics stack for the exercise.

The template CI uses a custom runner and repository variables, and its lint-install command needs review. Prepare reproducible Go checks and a PostgreSQL integration job that can run on the personal fork; preserve and document organization-only SonarQube requirements without fabricating success. Do not change organization settings or secrets.

## Execution and submission order

1. Review and approve this document and its assumptions.
2. Define the detailed API contract and migrations; add failing behavioral tests.
3. Implement the smallest correct transactional flow, then complete concurrency and failure coverage.
4. Run checks, review the diff, and document actual results and limitations.
5. Prepare the required PR sections: schema, idempotency, concurrency, run/test instructions, and tradeoffs.
6. Disclose Codex usage and include the full session transcript or all user prompts as required by the assignment. Rahul should review this record and supply an accurate description of his usual AI usage; do not invent it.

Implementation and a local commit were subsequently authorized. Pushing and PR creation still require separate authorization. This approach document was created locally before implementation; no approach-only PR was opened.
