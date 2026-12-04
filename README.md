# Wallet Transfer Service

A Go/PostgreSQL implementation of the [wallet transfer assignment](ASSIGNMENT.md). The API provides one durable transfer outcome per idempotency key, safe concurrent debits, and balanced double-entry ledger records. No soft deletion is used.

See [VERIFICATION.md](VERIFICATION.md) for actual check results, [APPROACH.md](APPROACH.md) for the initial design, [api/CONTRACT.md](api/CONTRACT.md) for the HTTP contract ([saved example requests](api/transfers.http)), and [AI_USAGE.md](AI_USAGE.md) for AI disclosure and prompts.

## Requirements

- Go 1.26.11 or newer. The module pins the patched minimum; Go can download the matching toolchain automatically.
- PostgreSQL 14 or newer. Docker Compose uses PostgreSQL 17; local testing also exercises PostgreSQL 14.
- `psql` for migrations/seeding, or use the container's `psql` as below.

## Run locally

```sh
docker compose up -d --wait
docker compose exec -T db psql -U wallet -d wallet -v ON_ERROR_STOP=1 < migrations/001_init.sql
docker compose exec -T db psql -U wallet -d wallet -v ON_ERROR_STOP=1 < migrations/002_protect_truncation.sql
docker compose exec -T db psql -U wallet -d wallet -v ON_ERROR_STOP=1 < migrations/seed.sql
docker compose exec -T db psql -U wallet -d wallet -v ON_ERROR_STOP=1 < scripts/development_roles.sql
docker compose exec -T db psql -U wallet -d wallet -v ON_ERROR_STOP=1 -v schema=public -v runtime_role=wallet_runtime < scripts/runtime_grants.sql
export DATABASE_URL='postgres://wallet_app:wallet_app_dev_only@127.0.0.1:5432/wallet?sslmode=disable'
make run
```

For a fresh disposable local database, set DATABASE_URL to the schema owner's URL and run `make migrate` and `make seed`. Set ADMIN_DATABASE_URL to that administrative URL, then run `make runtime-setup` once. Change DATABASE_URL to the wallet_app login before `make run`.

For an existing database with migration 001 already applied, run only migration 002 (`make harden` using the schema owner's URL), then set up the runtime role once. Never rerun migration 001 against an initialized database. Role creation scripts are also one-time; if roles already exist, review their memberships and reapply only runtime_grants.sql as needed. The migrations are atomic per file. No automatic migration or balance reset occurs at startup.

`HTTP_ADDR` defaults to `127.0.0.1:8080`. Database credentials are read only from `DATABASE_URL`; use TLS for any nonlocal database. The Compose administrator password and wallet_app password are for development only, and its published port is bound to loopback. No authentication is provided; do not expose this exercise to an untrusted network.

```sh
curl -i http://127.0.0.1:8080/transfers \
  -H 'Content-Type: application/json' \
  -d '{"idempotencyKey":"example-1","fromWalletId":"wallet_1","toWalletId":"wallet_2","amount":100}'
```

Repeat the same command: status and body are identical, and no additional debit occurs. Change only the amount while retaining the key: the API returns `409`. To attempt a new transfer, use a new key.

The sample wallets start at 10000 and 5000 minor units. Seeding never overwrites existing balances. Balances can be inspected using SQL; a balance endpoint is intentionally outside the required scope.

## Verification

```sh
make fmt-check vet test
export TEST_DATABASE_URL='postgres://wallet:wallet_dev_only@127.0.0.1:5432/wallet?sslmode=disable'
make integration
# Or run all of the above:
make check
go tool cover -func=coverage/integration.out
```

The integration suite requires a disposable PostgreSQL database with permission to create schemas. Each test creates an isolated schema, applies the migration, and drops the schema afterward. It fails explicitly if `TEST_DATABASE_URL` is missing: it never silently skips database verification. Do not use a production database.

Coverage includes domain and HTTP unit tests plus real PostgreSQL tests for durable replay, concurrent duplicate keys, concurrent payload conflicts, overspending, opposing transfers, replayed business failures, integer overflow, intermediate-write rollback, cancellation, and database ledger/state constraints. An HTTP test exercises the actual handler and service over a local listener. Race detection is included. Coverage reports are generated locally under ignored `coverage/`.

The GitHub CI workflow runs formatting, `go vet`, unit tests, and PostgreSQL integration tests on a hosted runner and uploads coverage. SonarQube remains restricted to the upstream organization because it requires that organization's runner and secrets; it is not claimed as locally verified.

## Transaction design

The service orchestrates the workflow; the PostgreSQL repository owns SQL and transaction mechanics; domain code validates input and makes balance decisions; the handler handles transport only.

A single `READ COMMITTED` transaction owns the unique idempotency claim, pending transfer, wallet locks, balance updates, ledger writes, terminal state, and serialized response. Both wallet rows are locked individually in sorted identifier order, so opposing transfers acquire locks consistently across service processes. No network calls or external side effects occur inside the transaction.

A conflicting idempotency insert waits for the owner. A subsequent SQL statement reads the winner's result using a fresh snapshot. Canonical validated fields are compared, so JSON formatting does not affect identity. A matching duplicate receives the exact stored status/body; a changed payload receives `409`. Keys have no expiry, so retries remain safe after service restarts. They are globally scoped for this single-tenant exercise.

`PENDING` is never committed. A successful attempt finalizes as `PROCESSED` with two ledger entries. A business rejection finalizes as `FAILED` with no balance changes or entries. Recorded failures are permanent for that key, even if the wallet is funded later. Malformed/invalid input does not reserve a key.

## Schema safeguards

- Primary/foreign keys and amount, balance, and state checks enforce local invariants.
- Unique `(transfer_id, type)` prevents duplicate debit or credit records.
- Deferred constraint triggers validate the entire ledger at commit: exactly one matching source debit and destination credit per processed transfer, and none for failed transfers. This enforces completeness as well as uniqueness.
- Deferred idempotency checks reject incomplete outcomes and ensure the result references the corresponding terminal transfer.
- Terminal transfers, ledger entries, and finalized idempotency records cannot be updated or deleted through ordinary SQL. A reversal would be a new explicit transfer, not history mutation.
- Requested wallet identifiers are retained on transfers even when a wallet is missing; ledger wallet references remain real foreign keys. This permits durable missing-wallet failures without orphan ledger entries.

Wallets store balances for efficient reads under row locks. Development funding is recorded as `opening_balance`; reconciliation is `opening_balance + credits - debits = balance`. Integration tests check this after concurrent workloads. Ledger triggers do not enforce this wallet reconciliation equation against arbitrary manual balance edits: write access to wallets must be restricted operationally. Use separate migration-owner and runtime credentials. The runtime grants permit required reads/inserts and specific column updates, with no DELETE, TRUNCATE, ownership, or schema CREATE privileges. Migration 002 also rejects ordinary TRUNCATE operations (including CASCADE and multi-table operations) on all four financial tables, even when invoked by the table owner. A privileged owner can still deliberately disable/drop safeguards; this is not protection against a malicious database administrator.

## Failures and operations

A crash or statement error before commit rolls back every side effect, including the key claim. A response lost after commit is resolved by retrying the same request and key. A commit error can have an unknown outcome: the service returns an error without asserting that no debit occurred. It never issues an automatic compensating transfer or creates a new key.

No internal automatic retries are used. Recognized transient failures return `503`; unexpected failures return `500`. Both instruct the caller to retry with the same key. PostgreSQL lock timeout is 2 seconds, request processing is bounded to 10 seconds, and the connection pool is capped at 10. An already-running duplicate may return `503` rather than waiting indefinitely. Startup validates configuration, database connectivity, and the expected idempotency table. Server header/body timeouts and a 4096-byte request limit bound resource usage. SIGINT/SIGTERM drain active HTTP requests before closing the database pool.

Structured JSON logs include request correlation, HTTP status, and duration. `X-Request-ID` identifies a request. Full bodies, keys, and raw database errors are excluded to avoid leaking SQL values or credentials. This intentionally limits diagnostics; production would add carefully sanitized database error classification and metrics.

## Deliberate limits

Single currency; integer minor units; pre-existing wallets; no wallet closure, authentication, multi-tenancy, external payment processing, queue, history API, or metrics stack. There is no claim of exactly-once network delivery: the guarantee is one committed database outcome per valid key with durable replay. The assignment's two-entry rule is interpreted as applying to successful transfers; rejected attempts must not pretend to move money.

## Submission

Work targets `solution/rahul-nehete` on the personal fork and ultimately a PR into upstream `main`. No commits or pushes are made by the implementation workflow without Rahul's authorization. Before final evaluation, review the actual verification record and AI disclosure, including Rahul's supplied personal-usage statement. Include all additional prompts if the session continues.

## Database roles

`scripts/development_roles.sql` creates a non-login wallet_runtime privilege group and the local-only wallet_app login. It revokes public-schema CREATE from PUBLIC, which matters on PostgreSQL 14. Run it only in the dedicated development database; roles are cluster-wide. Do not use wallet (the Compose administrator) as the service login.

For another environment, provision a fresh non-superuser application role with a securely managed password. Apply scripts/runtime_grants.sql as the schema owner with psql variables `schema` and `runtime_role`. The role must not own the schema/tables, inherit administrator roles, or have broader pre-existing grants. Ensure PUBLIC does not grant CREATE on the application's schema. Credential provisioning is deliberately separate from table migrations.

Development seeds and migrations require owner credentials; integration tests require a disposable test database and administrative rights to create/drop isolated test schemas and temporary test roles. Runtime privilege tests exercise transfers/replay/failures and verify that forbidden operations return permission-denied errors.
