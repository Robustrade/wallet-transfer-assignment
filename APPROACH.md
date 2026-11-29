# Wallet Transfer Service - Technical Approach

## 1. Understanding of the Problem

The objective of this assignment is to build a reliable
wallet-to-wallet transfer service that guarantees:

- Idempotent request handling.
- Double-entry ledger recording.
- Correct wallet balance tracking.
- Safe concurrent transfer execution.
- Atomic database transactions.
- Safe transfer state transitions.
- Exactly-once financial effects at the API level.

The primary focus will be on correctness, consistency,
retry safety, and maintainable code rather than feature
completeness.

## 2. Proposed Architecture

The implementation will follow a clean layered architecture
with clearly defined responsibilities.

### Handler Layer

- Handle HTTP requests and responses.
- Parse incoming request payloads.
- Validate the request structure and idempotency key.
- Reject blank, NUL-containing, and over-255-byte idempotency keys before database access.
- Delegate transfer processing to the service layer.
- Return the HTTP status and response body provided
  by the service.
- Avoid implementing business logic in HTTP handlers.

### Service Layer

- Orchestrate the wallet transfer workflow.
- Coordinate database transactions.
- Handle idempotency reservation and response replay.
- Validate business rules for new transfer requests.
- Enforce transfer state transitions.
- Coordinate wallet balance updates and ledger recording.
- Distinguish terminal business failures from retryable
  infrastructure failures.
- Bound transfer database work with a configurable
  deadline while preserving parent cancellation.

### Repository Layer

- Encapsulate database interactions.
- Perform wallet, transfer, ledger, and idempotency
  operations.
- Acquire database row-level locks.
- Execute persistence operations within the transaction
  provided by the service layer.
- Avoid placing business orchestration logic in repositories.

### Domain Layer

- Define wallet, transfer, and ledger entities.
- Define monetary value constraints.
- Maintain business invariants.
- Define valid transfer state transitions.
- Represent domain-specific errors and transfer outcomes.

## 3. Database Design

PostgreSQL will be used as the primary persistence layer.

The proposed database design includes the following tables.

### wallets

Stores wallet information and current balance.

Proposed fields:

- id
- balance
- created_at
- updated_at

Constraints:

- Primary key on id.
- Balance must not be negative.
- Monetary values will use integer minor units.

### transfers

Stores transfer details and processing status.

Proposed fields:

- id
- idempotency_key
- from_wallet_id
- to_wallet_id
- amount
- status
- failure_reason
- created_at
- updated_at

Constraints:

- Primary key on id.
- Unique constraint on idempotency_key.
- Foreign key references to source and destination wallets.
- Amount must be greater than zero.
- Source and destination wallets must be different.
- Status must be PENDING, PROCESSED, or FAILED.

### ledger_entries

Stores debit and credit entries associated with
successfully processed transfers.

Proposed fields:

- id
- transfer_id
- wallet_id
- entry_type
- amount
- created_at

Constraints:

- Primary key on id.
- Foreign key reference to transfers.
- Foreign key reference to wallets.
- Entry type must be DEBIT or CREDIT.
- Amount must be greater than zero.
- Unique constraint on transfer_id and entry_type.

Each successful transfer must produce exactly one DEBIT
and one CREDIT entry within the same transaction.

The unique constraint prevents duplicate entries of the
same type. The transaction workflow and integration tests
will enforce the requirement that both entries exist and
have equal amounts.

### idempotency_records

Stores durable request and response information required
for safe replay.

Proposed fields:

- idempotency_key
- request_payload
- response_status
- response_body
- created_at
- completed_at

Constraints:

- Primary key on idempotency_key.
- Completed records must contain a response status
  and response body.
- Response information may remain unset while the key
  is reserved inside an uncommitted transaction.

Idempotency records will exist independently of transfer
records so that terminal failures involving invalid wallet
references or invalid transfer details can be persisted
without violating transfer table constraints.

Indexes will be added where appropriate to support
transfer and ledger lookups.

## 4. API Contract

### Create Transfer

Endpoint:

POST /transfers

Content-Type:

application/json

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

- Parse the request and validate the idempotency key.
- Check whether the idempotency key already exists.
- Return the original stored HTTP status and response
  body for an existing idempotency key, regardless of
  changes to the transfer details.
- Validate transfer details for newly reserved keys.
- Execute successful transfers atomically.
- Persist terminal business failure responses.
- Prevent duplicate financial side effects.

### Proposed Successful Response

HTTP 201 Created

```json
{
  "transferId": "transfer_001",
  "status": "PROCESSED",
  "fromWalletId": "wallet_1",
  "toWalletId": "wallet_2",
  "amount": 100
}
```

### Proposed Business Failure Response

HTTP 422 Unprocessable Entity

```json
{
  "transferId": "transfer_002",
  "status": "FAILED",
  "error": {
    "code": "INSUFFICIENT_FUNDS",
    "message": "Insufficient wallet balance"
  }
}
```

The HTTP status codes and response structures are
proposed API design decisions.

Duplicate requests will return the original stored HTTP
status and response body.

Malformed JSON or requests with a blank, NUL-containing,
or over-255-byte idempotency key will be rejected because
they cannot participate in the idempotency contract.

For requests with a usable key, transfer-specific
validation (including PostgreSQL-unsupported NUL characters
in wallet IDs) will occur after idempotency resolution.

The 255-byte limit uses the UTF-8 encoded byte count rather
than Unicode character count. Valid keys are not normalized
or truncated.

## 5. Idempotency Strategy

Idempotency will be enforced using durable,
database-backed idempotency records.

The strategy will:

- Store each idempotency key with a unique constraint.
- Store the original request payload.
- Store request snapshots as `BYTEA` so escaped JSON NULs
  cannot fail before idempotency conflict resolution.
- Store the original HTTP response status and body.
- Replay the original result for duplicate keys.
- Replay the original result even when the same key
  is reused with different transfer details.
- Prevent another transfer from executing for an
  existing completed key.
- Persist successful and terminal business failure
  responses.
- Preserve idempotency across application restarts.

### Concurrent Requests with the Same Key

The implementation will use PostgreSQL uniqueness
constraints to coordinate concurrent requests.

The proposed reservation mechanism is:

INSERT INTO idempotency_records (...)
VALUES (...)
ON CONFLICT (idempotency_key) DO NOTHING;

The transaction that successfully inserts the record
will own the processing of that request.

A concurrent request attempting to reserve the same key
will wait for the conflicting transaction to complete,
subject to database and request timeouts.

If the original transaction commits, the duplicate
request will read and replay the committed response
using a subsequent SQL statement.

If the original transaction rolls back, another request
may acquire the key and safely process the transfer.

The idempotency reservation, request snapshot, financial
changes, transfer status, and final response will be
committed together within the same transaction.

A reservation without a completed response will not be
committed independently.

Retryable infrastructure failures will not be persisted
as terminal business outcomes.

### Request Snapshot Representation

The initial schema used JSONB for the request snapshot.
A changed duplicate request can contain a wallet ID whose
JSON escape decodes to NUL, which JSONB rejects before
`ON CONFLICT` decides that the idempotency key already
exists. Migration `000010_store_idempotency_payload_as_bytes.sql`
converts `request_payload` to BYTEA using UTF-8 JSON text
for existing rows. New request snapshots are marshaled by
Go and stored as bytes. BYTEA accepts the complete encoded
request without JSONB semantic conversion before conflict
resolution. Replay remains based on the stored status and
response body; request snapshots are not used to compare
changed payloads. Earlier migrations and their checksums
remain unchanged. The 255-byte key limit is enforced
before database access rather than adding a constraint that
could make migration fail for retained legacy keys. A stored
legacy key longer than 255 bytes is preserved in the table
but is rejected by current API validation and therefore
cannot be replayed through the API.

For a newly reserved key, wallet ID NUL validation returns
a deterministic terminal `422 INVALID_WALLET_ID` result
before any wallet ID is bound to a PostgreSQL TEXT operation.
For an existing key, the response is replayed first,
regardless of changed wallet IDs.

## 6. Transaction and Concurrency Strategy

The transfer workflow will use PostgreSQL transactions
to guarantee atomicity and concurrency safety.

The proposed transaction isolation level is READ COMMITTED,
combined with database uniqueness constraints and explicit
wallet row-level locking.

### Transaction Workflow

1. Begin a database transaction.

2. Attempt to reserve the idempotency key using the
   database uniqueness constraint.

3. If the key already exists, retrieve the original
   committed response and complete the transaction
   without executing another transfer.

4. Validate the transfer details for a newly reserved key.

5. If the transfer details are invalid, persist the
   terminal failure response in the idempotency record,
   commit the transaction, and return the failure.

6. Acquire source and destination wallet locks in a
   deterministic order using SELECT FOR UPDATE.

7. Verify that both wallet records exist.

8. If a wallet does not exist, persist the terminal
   failure response in the idempotency record without
   creating a transfer row that violates foreign key
   constraints. Commit and return the failure.

9. Create a transfer record with PENDING status.

10. Validate the available source wallet balance while
    holding the wallet locks.

11. If the source balance is insufficient:

    - Transition the transfer from PENDING to FAILED.
    - Record the failure reason.
    - Persist the original failure response.
    - Do not modify wallet balances.
    - Do not create ledger entries.
    - Commit the transaction.
    - Return the stored failure response.

12. If the transfer can be processed successfully:

    - Debit the source wallet.
    - Credit the destination wallet.
    - Create the DEBIT ledger entry.
    - Create the CREDIT ledger entry.
    - Transition the transfer from PENDING to PROCESSED.
    - Persist the original successful response.

13. Commit the transaction before returning the result.

### Locking Strategy

Wallet records will be locked in a consistent order
based on their identifiers.

The source and destination roles will remain unchanged
regardless of the order in which locks are acquired.

The balance check and balance updates will occur while
the required wallet locks are held.

This prevents concurrent transfers from spending the
same available balance more than once.

Deterministic lock ordering reduces deadlock risk.

### Transaction Failure Handling

Terminal business failures will be committed with their
original responses and without financial side effects.

Retryable database or infrastructure failures will cause
uncommitted changes to be rolled back.

If the commit outcome is uncertain, a subsequent request
using the same idempotency key will discover whether the
original result was committed.

This strategy prevents duplicate financial effects even
when a response is lost after a successful commit.

## 7. Double-Entry Ledger

Every successfully processed transfer must generate
exactly two ledger entries:

- DEBIT entry for the source wallet.
- CREDIT entry for the destination wallet.

Both entries will:

- Reference the same transfer.
- Contain the same positive monetary amount.
- Reference the appropriate wallet.
- Be created within the same database transaction.

The debit and credit amounts must be equal, ensuring
that the ledger remains balanced.

Wallet balance updates, ledger entries, transfer status,
and the idempotency response must commit atomically.

Failed transfers must not create ledger entries or
modify wallet balances.

If ledger creation fails, all uncommitted financial
changes must be rolled back.

The total balance across the source and destination
wallets must remain unchanged after a successful transfer.

## 8. Transfer State Management

The transfer lifecycle will support:

- PENDING
- PROCESSED
- FAILED

Allowed transitions:

- PENDING -> PROCESSED
- PENDING -> FAILED

PROCESSED and FAILED are terminal states.

Terminal transfers must not transition back to PENDING.

State transitions will be guarded through service-level
validation and conditional database updates.

A successful transfer will move from PENDING to PROCESSED
within the same transaction.

A valid transfer that fails due to insufficient funds
will move from PENDING to FAILED and be committed without
financial side effects.

Requests with invalid wallet references or invalid
transfer details will have their failure responses
persisted in the idempotency table without creating
invalid transfer records.

Duplicate requests will replay the original outcome
rather than initiating new state transitions.

## 9. Failure Handling and Retry Safety

Failures will be classified into two categories.

### Terminal Business Failures

Examples:

- Insufficient wallet balance.
- Invalid wallet identifiers.
- Invalid transfer amount.
- Transfers to the same wallet.
- Monetary values exceeding supported limits.

Terminal failure responses will be stored durably
against the idempotency key.

Where a valid transfer record exists, its status will
transition to FAILED.

No wallet balance changes or ledger entries will be
committed for failed transfers.

A subsequent request with the same idempotency key
will replay the original failure even if the underlying
business conditions have changed.

For example, a transfer that failed due to insufficient
funds must continue returning the original failure
after the source wallet receives additional funds.

A new transfer attempt requires a new idempotency key.

### Retryable Infrastructure Failures

Examples:

- Database connection failures.
- Transaction deadlocks.
- Transient database errors.
- Database lock timeouts.

Uncommitted transaction changes will be rolled back.

A retryable error response will be returned where
appropriate.

Retries will use the same idempotency key.

If the original transaction committed but its response
was lost, the original stored response will be replayed.

If the original transaction did not commit, a retry
may safely process the request.

The implementation will not assume that a failed
network response necessarily means the database
transaction failed.

## 10. Testing Strategy

Testing will focus on observable business behavior,
transaction safety, and data consistency.

The implementation will follow the Red-Green-Refactor
testing discipline.

### Unit Tests

Planned scenarios:

- Valid transfer details.
- Invalid transfer amount.
- Missing or invalid idempotency key.
- Source and destination wallets being the same.
- Valid transfer state transitions.
- Rejection of invalid state transitions.
- Classification of business and infrastructure failures.

### API and Service Tests

Planned scenarios:

- Successful wallet transfer.
- Insufficient balance.
- Invalid wallet identifiers.
- Duplicate idempotency key replays the original response.
- Same key with different transfer details replays the
  original response without executing another transfer.
- Terminal failure remains replayable after wallet funding.
- Invalid transfer details remain replayable using
  the original idempotency key.
- Original HTTP status and response body are preserved.
- Response replay after a successful commit and lost response.
- Safe retry after a rolled-back transaction.

### Database Integration Tests

Planned scenarios:

- Correct source wallet debit.
- Correct destination wallet credit.
- Exactly two ledger entries per successful transfer.
- Equal debit and credit amounts.
- Ledger consistency and balance conservation.
- No ledger entries for failed transfers.
- No balance changes for failed transfers.
- FAILED transfer status is persisted for insufficient funds.
- Transaction rollback after an injected persistence failure.
- Idempotency survives application restarts.
- Database constraints prevent invalid records.

### Concurrency Tests

Planned scenarios:

- Concurrent requests using the same idempotency key.
- Concurrent requests with different transfer details
  using the same idempotency key.
- Concurrent transfers from the same source wallet.
- Prevention of double spending.
- Concurrent transfers in opposite directions.
- No duplicate ledger entries under concurrent requests.
- Correct final wallet balances after concurrent transfers.

Integration tests will use PostgreSQL to verify actual
database transaction and locking behavior.

Go's race detector will also be used to identify
application-level data races.

The race detector will complement, rather than replace,
database concurrency tests.

## 11. Observability

The implementation will include structured logging and
meaningful error handling.

Logs should help identify:

- Request identifiers.
- Transfer identifiers.
- Transfer outcomes.
- Idempotency replay events.
- Business failure reasons.
- Database transaction failures.
- Transaction duration where appropriate.

Sensitive information and full financial request
payloads should not be included in application logs.

Internal database errors should not be exposed directly
to API consumers.

## 12. Assumptions and Trade-offs

### Technology Stack

- Go will be used as the implementation language,
  aligned with the backend role requirements.
- Go's standard net/http package will be used for
  HTTP request handling.
- PostgreSQL will be used for persistence.
- PostgreSQL will be accessed using the pgx driver.
- SQL migrations will define the database schema.
- Go's standard testing package will be used for tests.
- gofmt will be used for code formatting.
- golangci-lint will be used for linting.
- GitHub Actions will be used for automated checks.

### Monetary Representation

- Monetary amounts will use integer minor units.
- Floating-point arithmetic will not be used for balances.
- The initial implementation assumes a single currency.
- Monetary values must remain within supported integer limits.
- Balance updates must not cause negative balances
  or integer overflow.

### Consistency and Persistence

- Stored wallet balances will be maintained transactionally
  alongside ledger entries.
- PostgreSQL will be the source of truth.
- Database constraints will enforce invariants wherever
  practical.
- Row-level locking will protect concurrent wallet updates.
- Idempotency records will be retained for the lifetime
  of this assignment's stored transfer history.

### Scope

- The initial implementation will prioritize correctness
  and simplicity over unnecessary distributed-system
  complexity.
- External event queues and distributed transactions
  are outside the initial scope.
- Authentication, multi-currency transfers, and external
  payment integrations are outside the initial scope.
- Optional functionality will be considered only after
  the core requirements are implemented and tested.

These are proposed implementation decisions and will be
documented in the final submission.

## 13. AI Usage

OpenAI ChatGPT has been used as an engineering assistance
tool for:

- Understanding the assignment requirements.
- Drafting the initial technical approach.
- Discussing architecture and implementation strategies.
- Identifying edge cases and potential race conditions.
- Reviewing database and transaction strategies.
- Improving test scenarios.
- Assistance with Git commands and PR preparation.

GitHub Copilot provided automated review feedback on
the initial documentation pull request.

The technical approach was revised to address:

- Original-result replay when an idempotency key is reused
  with different transfer details.
- Durable persistence of terminal business failures
  for subsequent idempotent replay.

AI-generated suggestions and code will be reviewed,
tested, and understood before inclusion in the final
implementation.

The complete AI conversation transcript, or all prompts
if transcript sharing is not possible, will be maintained
for submission as requested in the assignment.

## 14. Implementation Plan

The implementation will follow this sequence:

1. Review the assignment requirements and repository
   evaluation criteria.

2. Finalize the technical approach and API contract.

3. Configure the Go and PostgreSQL development environment.

4. Initialize the project structure and dependencies.

5. Define database schema, migrations, and constraints.

6. Write initial failing tests for core transfer behavior.

7. Implement the domain and repository layers.

8. Implement atomic transfer processing and ledger recording.

9. Add failing tests for idempotency and failure replay.

10. Implement durable idempotency handling.

11. Add concurrency tests and implement wallet locking.

12. Implement the HTTP API handler and response mapping.

13. Verify unit, API, integration, and concurrency tests.

14. Refactor the implementation while preserving behavior.

15. Configure linting, formatting, and automated CI checks.

16. Update the README with setup instructions, API examples,
    design decisions, and testing commands.

17. Prepare the AI disclosure and final submission.

18. Raise the final implementation pull request from the
    solution branch into the upstream main branch.

Development will use small, meaningful commits that
represent logical changes.

The primary objective is to deliver a clear, correct,
testable, and reliable wallet transfer service.

## 15. Review Remediation

The implemented service caps idempotency keys at 255 UTF-8
bytes and rejects blank or NUL-containing keys before
database access. Wallet IDs containing NUL are validated
after idempotency resolution and stored as a replayable
terminal business failure for a new key.

Migration `000010_store_idempotency_payload_as_bytes.sql`
converts existing JSONB request snapshots into UTF-8
serialized JSON text stored as BYTEA. New snapshots are
stored as marshaled bytes, preventing JSONB conversion from
failing before `ON CONFLICT` can resolve a duplicate key.
Existing response status/body data and prior migration
checksums are preserved.

`TRANSFER_TIMEOUT` defaults to 10 seconds and bounds the
entire transfer transaction, including pool acquisition,
idempotency reservation waits, wallet locks, SQL operations,
and commit. Parent cancellation and earlier deadlines are
preserved. Transient timeout outcomes roll back rather than
being stored as terminal failures; rollback uses a separate
five-second cleanup context.

HTTP shutdown remains graceful-first. If it times out or
fails, the server logs the shutdown error and force-closes
active connections, canceling in-flight request contexts
before deferred database pool cleanup.

Regression coverage includes key byte boundaries, escaped
NUL replay, terminal NUL wallet-ID failures, transfer lock
and pool acquisition timeouts, parent cancellation,
rollback/retry, and active-request cancellation on server
force-close. Actual command results are recorded in the
README only after the corresponding checks run.