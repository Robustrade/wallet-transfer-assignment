    # Wallet Transfer Service – Technical Approach

## 1. Understanding of the Problem

The objective of this assignment is to build a reliable wallet-to-wallet transfer service that guarantees:

- Idempotent request handling.
- Double-entry ledger recording.
- Correct wallet balance tracking.
- Safe concurrent transfer execution.
- Atomic database transactions.
- Safe transfer state transitions.

The primary focus will be on correctness, consistency, retry safety, and maintainable code rather than feature completeness.

## 2. Proposed Architecture

I plan to follow a clean layered architecture with the following responsibilities:

### Handler Layer
- Handle HTTP requests and responses.
- Validate incoming request payloads.
- Map application errors to appropriate HTTP responses.
- Delegate business operations to the service layer.

### Service Layer
- Orchestrate the wallet transfer workflow.
- Handle idempotency checks.
- Coordinate database transactions.
- Enforce business rules and transfer state transitions.

### Repository Layer
- Handle database interactions.
- Perform wallet, transfer, and ledger operations.
- Encapsulate persistence logic.

### Domain Layer
- Define wallet, transfer, and ledger entities.
- Maintain business invariants.
- Define valid transfer state transitions.

## 3. Database Design

The proposed database design includes the following tables:

### wallets
Stores wallet information and current balance.

### transfers
Stores transfer details, source wallet, destination wallet, amount, and transfer status.

### ledger_entries
Stores debit and credit entries associated with each transfer.

### idempotency_records
Stores idempotency keys and the original request/result information required to handle duplicate requests.

Database constraints and indexes will be used to enforce data integrity and improve lookup performance.

PostgreSQL is the preferred database as specified in the assignment.

## 4. API Contract

### Create Transfer

Endpoint:

`POST /transfers`

Example request:

```json
{
  "idempotencyKey": "abc123",
  "fromWalletId": "wallet_1",
  "toWalletId": "wallet_2",
  "amount": 100
}
```

Expected behavior:

- Validate the request.
- Prevent transfers with invalid wallet details or amounts.
- Return the original result for duplicate idempotency keys.
- Execute successful transfers atomically.
- Return an appropriate response for failed transfers.

## 5. Idempotency Strategy

Idempotency will be enforced using a database-backed idempotency record.

- Store the idempotency key with a unique constraint.
- Associate it with the original request and transfer result.
- Detect duplicate requests using the stored key.
- Return the original result without repeating transfer side effects.
- Handle concurrent requests using database uniqueness guarantees and transaction safety.

If the same key is reused with different request details, the request should be rejected rather than silently executing a different transfer.

## 6. Transaction and Concurrency Strategy

The transfer workflow will use database transactions to ensure atomicity.

Proposed approach:

1. Begin a database transaction.
2. Validate and reserve the idempotency key.
3. Lock source and destination wallet records.
4. Acquire wallet locks in a deterministic order to reduce deadlock risk.
5. Validate sufficient source wallet balance.
6. Create the transfer record.
7. Debit the source wallet.
8. Credit the destination wallet.
9. Create the corresponding ledger entries.
10. Update transfer status.
11. Commit the transaction.

If an operation fails, the transaction should roll back to prevent partial balance updates or inconsistent ledger entries.

The locking strategy will ensure that concurrent transfers cannot spend the same available balance more than once.

## 7. Double-Entry Ledger

Every successfully processed transfer must generate exactly two ledger entries:

- DEBIT entry for the source wallet.
- CREDIT entry for the destination wallet.

Both entries must be created within the same database transaction.

The debit and credit amounts must be equal, ensuring that the ledger remains balanced.

Failed transfers must not produce partial ledger entries.

## 8. Transfer State Management

The transfer lifecycle will support the states defined in the assignment:

- PENDING
- PROCESSED
- FAILED

Allowed transitions:

- PENDING → PROCESSED
- PENDING → FAILED

State transitions will be guarded to ensure retries and duplicate requests cannot cause repeated or invalid processing.

## 9. Failure Handling and Retry Safety

The implementation will consider the following scenarios:

- Duplicate requests.
- Insufficient wallet balance.
- Invalid wallet identifiers.
- Database transaction failures.
- Concurrent transfer attempts.
- Network failures and client retries.
- Duplicate delivery of the same request.

The system will ensure that retries do not create duplicate transfers or ledger entries.

Database transaction rollback and idempotency guarantees will be used to maintain consistency.

## 10. Testing Strategy

Testing will focus on observable business behavior.

Planned test scenarios:

- Successful wallet transfer.
- Insufficient balance.
- Duplicate idempotency key.
- Same key with different request details.
- Correct debit and credit ledger entries.
- Ledger consistency.
- Database rollback on failure.
- Concurrent transfers from the same wallet.
- Safe transfer state transitions.

Where possible, integration tests will verify actual database transaction and concurrency behavior.

The implementation will follow the Red-Green-Refactor testing discipline described in the assignment.

## 11. Observability

The implementation will include meaningful error handling and structured logging where appropriate.

Logs should help identify:

- Transfer identifiers.
- Request identifiers.
- Transfer outcomes.
- Failure reasons.
- Transaction failures.

Sensitive information should not be included in logs.

## 12. Assumptions and Trade-offs

- PostgreSQL will be preferred for persistence.
- Stored wallet balances will be maintained transactionally alongside ledger entries.
- Database constraints will be used wherever possible to enforce invariants.
- Row-level locking will be considered for concurrent wallet updates.
- The initial implementation will prioritize correctness and simplicity over unnecessary distributed-system complexity.

Final implementation details may be adjusted based on the existing repository structure and technology stack.

## 13. AI Usage

ChatGPT will be used as an engineering assistance tool for:

- Discussing architecture and implementation approaches.
- Identifying edge cases and potential race conditions.
- Reviewing database and transaction strategies.
- Improving test scenarios.
- Reviewing code quality and maintainability.

All suggestions and generated code will be reviewed, tested, and understood before being included in the final implementation.

The relevant AI conversation transcript or prompts will be maintained separately for submission as requested in the assignment.

## 14. Implementation Plan

The implementation will follow this sequence:

1. Inspect the existing repository and technology stack.
2. Finalize the database schema and constraints.
3. Implement the domain and repository layers.
4. Implement the transfer service and idempotency handling.
5. Add transaction and concurrency safety.
6. Implement the API handler.
7. Add unit and integration tests.
8. Update documentation and verify the complete workflow.

The primary objective is to deliver a clear, correct, testable, and reliable wallet transfer service.