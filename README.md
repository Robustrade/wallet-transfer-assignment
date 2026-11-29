# Wallet Transfer Service

A Go and PostgreSQL implementation of the Robustrade wallet-transfer coding assignment. It demonstrates atomic wallet-to-wallet transfers, durable idempotency, concurrent debit safety, and a double-entry ledger. This is an assignment solution, not a claim of production readiness.

The original assignment and reviewer rubric remain in [ASSIGNMENT.md](./ASSIGNMENT.md) and [evaluation_guide.md](./evaluation_guide.md). The reviewed design is in [APPROACH.md](./APPROACH.md).

## Implemented requirements

- `POST /transfers` with bounded JSON request parsing and stable response contracts.
- Atomic balance changes and ledger writes in PostgreSQL.
- Durable idempotency with exact original status/body replay, including requests whose details change.
- Idempotency keys are opaque strings limited to 255 UTF-8 bytes; blank, oversized, and NUL-containing keys are rejected before database access.
- Wallet IDs containing PostgreSQL-unsupported NUL characters are terminally rejected only after idempotency resolution.
- Durable terminal business-failure responses; retryable infrastructure failures roll back.
- Configurable, bounded transfer processing and rollback cleanup.
- Deterministic wallet row locking to prevent deadlocks between opposite-direction transfers and prevent double spending.
- `PENDING`, `PROCESSED`, and `FAILED` transfer states with guarded transitions.
- Database constraints, service-level cross-row invariants, isolated-schema PostgreSQL tests, and handler tests.

Optional wallet lookup and transfer history APIs are not implemented.

## Technology and package layout

The module targets Go 1.24.0 and uses `net/http`, `pgx/v5`/`pgxpool`, `log/slog`, PostgreSQL, and the standard Go test package. The authenticated local verification ran with Go 1.27.4; a Go 1.24.0 toolchain run remains unverified. The small dependency set keeps transaction boundaries explicit and avoids introducing a framework or ORM.

```text
cmd/server/                 HTTP application entry point and graceful shutdown
cmd/migrate/                Versioned migration runner entry point
internal/config/             Environment-based configuration
internal/database/           PostgreSQL pool setup
internal/domain/             Transfer, wallet, ledger types and validation
internal/handler/            HTTP parsing, transport errors, response forwarding
internal/repository/         PostgreSQL transaction and persistence operations
internal/service/             Transfer workflow and business invariants
migrations/                  Embedded, checksummed SQL migrations
scripts/seed_dev.sql          Repeatable development wallets
scripts/verify_local.ps1      Authenticated local verification and API smoke test
tests/integration/            PostgreSQL-backed service, schema, and API tests
```

## Data model and integrity boundaries

The migrations create:

- `wallets`: text identifier and non-negative signed `BIGINT` balance.
- `transfers`: generated UUID, source/destination wallet references, positive `BIGINT` amount, unique idempotency key, state, and optional failure reason.
- `ledger_entries`: transfer and wallet references, `DEBIT`/`CREDIT` type, positive amount, and a uniqueness constraint on `(transfer_id, entry_type)`.
- `idempotency_records`: unique key, original request snapshot as `BYTEA`, HTTP status, exact serialized response bytes, and completion time. A deferred constraint trigger prevents an incomplete reservation from being committed.
- `schema_migrations`: applied migration version, filename, and SHA-256 checksum.

PostgreSQL enforces row-level types, primary/foreign keys, unique keys, allowed states and entry types, positive amounts, non-negative balances, distinct transfer wallets, and one entry of each type per transfer. The service and transaction enforce invariants spanning rows: atomic debit/credit/ledger writes, matching transfer and ledger wallet directions, exactly two equal ledger entries for a successful transfer, balanced totals, valid state transitions, and no financial side effects for failures. The database constraints alone do not prove all of those cross-row rules.

## Transfer workflow

1. The handler rejects malformed or oversized transport input and requires a usable idempotency key. It deliberately does not pre-validate transfer details before the service gets a chance to resolve an existing key.
2. At PostgreSQL `READ COMMITTED`, the repository starts one transaction and atomically reserves the unique idempotency key. The request snapshot is stored as `BYTEA`: unlike `JSONB`, it accepts escaped JSON NULs before conflict resolution and retains the exact marshaled bytes. A conflict reads the previously stored status and response body and commits without re-running transfer side effects.
3. For a new key, the service validates transfer details (including rejecting NUL in wallet IDs), locks both wallet rows in lexicographic ID order, and checks wallet existence, sufficient funds, and destination `BIGINT` overflow after acquiring the locks. The wallet-ID validation is deliberately after reservation so changed details on a completed key replay the original response.
4. It applies the debit and credit, inserts one debit and one credit ledger entry of the same amount, transitions the transfer, and stores the original HTTP status and JSON bytes—all in the same transaction.
5. Terminal business failures store a replayable 422 response without balance or ledger changes. Infrastructure errors roll back the key reservation and financial work. If commit outcome is uncertain, the API returns a safe 503 and instructs the caller to retry using the same key.
6. The handler forwards the service-provided status and bytes rather than re-serializing a stored response.

An idempotency key is globally unique in the database and has no expiry in this assignment implementation. Keys should be treated as opaque, non-secret request identifiers, limited to 255 UTF-8 bytes, and must not contain NUL. The API does not truncate or normalize keys.

The 255-byte limit is enforced in the handler and service before database access. No new database key-length check was added, avoiding a migration failure or alteration of retained records. However, the API rejects every key longer than 255 bytes, including a key stored by an older deployment, so such a legacy record remains in the database but cannot be replayed through the updated API.

The sequential migration `000010_store_idempotency_payload_as_bytes.sql` changes the request snapshot from `JSONB` to `BYTEA`. Existing JSONB snapshots are converted to their UTF-8 JSON text representation; the saved response status/body and idempotency keys are unchanged. Earlier migrations are not modified.

## Prerequisites

- Go 1.24 or newer.
- PostgreSQL 17 (the CI workflow runs PostgreSQL 17.12).
- `psql` and `pg_isready` for database setup and the local verification script.
- A `wallet_app` role and `wallet_transfer` database. The application role must be able to create schemas in the database for isolated integration tests.

The application does not load `.env` files. Set configuration in the process environment; keep real credentials in a local secret manager or masked prompt, never in source control.

| Variable | Default | Purpose |
|---|---|---|
| `HTTP_ADDR` | `:8080` | HTTP listen address |
| `DB_HOST` | `localhost` | PostgreSQL host |
| `DB_PORT` | `5432` | PostgreSQL port |
| `DB_NAME` | `wallet_transfer` | Database name |
| `DB_USER` | `wallet_app` | Database user |
| `DB_PASSWORD` | empty | Database password |
| `DB_SSLMODE` | `disable` | PostgreSQL SSL mode |
| `DB_CONNECT_TIMEOUT` | `5s` | Database connection timeout |
| `SHUTDOWN_TIMEOUT` | `10s` | Graceful HTTP shutdown timeout |
| `TRANSFER_TIMEOUT` | `10s` | Maximum time for one transfer, including pool acquisition, idempotency waits, SQL/row locks, and commit |

`DB_SSLMODE=disable` is suitable only for the stated local development setup. Choose an appropriate secure mode for any remote database.

## Database setup

Create the `wallet_app` role and `wallet_transfer` database using the PostgreSQL administrator account if they do not already exist. Do not run destructive database resets. Configure the password securely in the current shell:

### PowerShell

```powershell
$secure = Read-Host "wallet_app database password" -AsSecureString
$ptr = [Runtime.InteropServices.Marshal]::SecureStringToBSTR($secure)
try {
    $env:DB_PASSWORD = [Runtime.InteropServices.Marshal]::PtrToStringBSTR($ptr)
    go run .\cmd\migrate
} finally {
    $env:DB_PASSWORD = $null
    [Runtime.InteropServices.Marshal]::ZeroFreeBSTR($ptr)
    $secure.Dispose()
}
```

### Linux/macOS

```sh
set -e
read -s -p "wallet_app database password: " DB_PASSWORD
printf '\n'
export DB_PASSWORD
go run ./cmd/migrate
export PGPASSWORD="$DB_PASSWORD"
psql -h localhost -p 5432 -U wallet_app -d wallet_transfer -w -v ON_ERROR_STOP=1 -f ./scripts/seed_dev.sql
unset PGPASSWORD
unset DB_PASSWORD
```

The migration runner applies pending embedded SQL migrations under a PostgreSQL advisory lock and a transaction. It rejects changed checksums for already-applied migrations and rejects database migrations absent from the current build. Running it again is safe.

## Development wallets

After migrations, seed wallets with `psql -v ON_ERROR_STOP=1 -f scripts/seed_dev.sql`. For example, in PowerShell, set `PGPASSWORD` from a masked prompt (not a command-line argument) and then run:

```powershell
$secure = Read-Host "wallet_app database password" -AsSecureString
$ptr = [Runtime.InteropServices.Marshal]::SecureStringToBSTR($secure)
try {
    $env:PGPASSWORD = [Runtime.InteropServices.Marshal]::PtrToStringBSTR($ptr)
    psql -h localhost -p 5432 -U wallet_app -d wallet_transfer -w -v ON_ERROR_STOP=1 -f .\scripts\seed_dev.sql
    if ($LASTEXITCODE -ne 0) { throw "psql failed with exit code $LASTEXITCODE" }
} finally {
    $env:PGPASSWORD = $null
    [Runtime.InteropServices.Marshal]::ZeroFreeBSTR($ptr)
    $secure.Dispose()
}
```

| Wallet ID | Initial balance (minor units) | Use |
|---|---:|---|
| `dev-wallet-1` | 100000 | General transfer source |
| `dev-wallet-2` | 100000 | General transfer destination |
| `dev-wallet-low-balance` | 25 | Insufficient-funds examples |
| `dev-wallet-zero` | 0 | Zero-balance examples |
| `dev-wallet-concurrency` | 100000 | Concurrent transfer demonstrations |

The seed inserts missing rows with `ON CONFLICT DO NOTHING`. It never resets an existing wallet balance. Balances may change as transfers are made; these are initial values, not a promise that a wallet remains funded.

For an interactive secure local check that prompts once, applies migrations twice, runs integration/concurrency/coverage checks, seeds missing wallets, and performs a live HTTP smoke test, run:

```powershell
.\scripts\verify_local.ps1
```

The live smoke tests intentionally leave one one-unit successful transfer with its balanced ledger entries and one terminal insufficient-funds failure record; the latter has no ledger or balance effects. The script does not restore or reset wallet balances. It refuses to use an already-occupied HTTP port and stops only the server process it starts.

## Run the application

With migrations applied and `DB_PASSWORD` configured in the shell:

```powershell
go run .\cmd\server
```

```sh
go run ./cmd/server
```

The server checks database connectivity before listening and uses structured `slog` logging. On a termination signal it first attempts graceful HTTP shutdown for `SHUTDOWN_TIMEOUT`; if that fails or times out, it force-closes the server so active request contexts are canceled. Transfer transactions roll back using an independent cleanup context capped at five seconds before the database pool is closed.

## API contract

### `POST /transfers`

Content type: `application/json`.

Request:

```json
{
  "idempotencyKey": "manual-transfer-001",
  "fromWalletId": "dev-wallet-1",
  "toWalletId": "dev-wallet-2",
  "amount": 100
}
```

`amount` is a positive integer number of minor units represented by a signed 64-bit integer. The key must be non-empty after trimming. Once a structurally valid request has a usable key, invalid transfer details (empty wallet IDs, same wallet, non-positive amount, missing wallets, insufficient funds, or destination overflow) are terminal business results persisted for that key. Invalid JSON, multiple JSON documents, oversized bodies, a missing/unusable key, and values that cannot decode as `int64` are transport errors and are not reserved.

Successful transfer response (`201 Created`):

```json
{
  "transferId": "a database-generated UUID",
  "status": "PROCESSED",
  "fromWalletId": "dev-wallet-1",
  "toWalletId": "dev-wallet-2",
  "amount": 100
}
```

For a new local manual run, generate a unique key and verify both identical and changed-payload replay:

```powershell
$transferKey = "manual-transfer-$([Guid]::NewGuid().ToString('N'))"
$body = [ordered]@{
    idempotencyKey = $transferKey
    fromWalletId   = "dev-wallet-1"
    toWalletId     = "dev-wallet-2"
    amount         = 100
} | ConvertTo-Json -Compress
$first = Invoke-WebRequest -Method Post -Uri http://localhost:8080/transfers `
    -ContentType "application/json" -Body $body -UseBasicParsing
$identicalReplay = Invoke-WebRequest -Method Post -Uri http://localhost:8080/transfers `
    -ContentType "application/json" -Body $body -UseBasicParsing
$changedBody = [ordered]@{
    idempotencyKey = $transferKey
    fromWalletId   = "dev-wallet-2"
    toWalletId     = "dev-wallet-1"
    amount         = 999999
} | ConvertTo-Json -Compress
$changedReplay = Invoke-WebRequest -Method Post -Uri http://localhost:8080/transfers `
    -ContentType "application/json" -Body $changedBody -UseBasicParsing
if ($first.StatusCode -ne 201 -or $identicalReplay.Content -cne $first.Content -or
    $changedReplay.StatusCode -ne $first.StatusCode -or $changedReplay.Content -cne $first.Content) {
    throw "Transfer/replay verification failed."
}
$transfer = $first.Content | ConvertFrom-Json
$transfer
```

Terminal business failure (`422 Unprocessable Entity`), for example insufficient funds:

```json
{
  "transferId": "a database-generated UUID",
  "status": "FAILED",
  "fromWalletId": "dev-wallet-low-balance",
  "toWalletId": "dev-wallet-2",
  "amount": 100,
  "error": {
    "code": "INSUFFICIENT_FUNDS",
    "message": "source wallet has insufficient funds"
  }
}
```

A failure before a transfer row can be created, such as a missing or invalid wallet ID, has no `transferId`. Repeating a terminal failure key returns the stored original status and body even if the wallet is later funded.

For a fresh insufficiency demonstration while `dev-wallet-low-balance` still has its initial 25 units, use a unique key and amount 26:

```powershell
$failureKey = "manual-insufficient-$([Guid]::NewGuid().ToString('N'))"
$failureBody = [ordered]@{
    idempotencyKey = $failureKey
    fromWalletId   = "dev-wallet-low-balance"
    toWalletId     = "dev-wallet-2"
    amount         = 26
} | ConvertTo-Json -Compress
curl.exe --include --request POST http://localhost:8080/transfers `
    --header "Content-Type: application/json" --data-raw $failureBody
curl.exe --include --request POST http://localhost:8080/transfers `
    --header "Content-Type: application/json" --data-raw $failureBody
```

Inspect the persisted wallet balances and the successful transfer's two ledger entries with `psql`; `-W` prompts interactively and keeps the password out of the command line:

```powershell
psql -h localhost -p 5432 -U wallet_app -d wallet_transfer -W -v ON_ERROR_STOP=1 `
    -c "SELECT id, balance FROM wallets WHERE id IN ('dev-wallet-1', 'dev-wallet-2', 'dev-wallet-low-balance') ORDER BY id;"
psql -h localhost -p 5432 -U wallet_app -d wallet_transfer -W -v ON_ERROR_STOP=1 `
    -c "SELECT entry_type, wallet_id, amount FROM ledger_entries WHERE transfer_id = '$($transfer.transferId)'::uuid ORDER BY entry_type;"
```

### Idempotency replay

Resend the same key to replay the first status and response bytes. The first transfer remains authoritative even if the next request has changed details. In the example above, `$changedReplay` uses the same key with changed wallet IDs and amount; `$changedBody` can also be sent with `curl.exe`:

```powershell
$changedBody = '{"idempotencyKey":"manual-transfer-001","fromWalletId":"dev-wallet-2","toWalletId":"dev-wallet-1","amount":999999}'
curl.exe --include --request POST http://localhost:8080/transfers `
    --header "Content-Type: application/json" `
    --data-raw $changedBody
```

Use a unique key for each new manual transfer. A `503 Service Unavailable` means the outcome could not be confirmed; retry the identical key rather than submitting a new key. The API also supports `400` for malformed/invalid requests, `405` for a non-POST method, and `413` for an oversized body.

## Tests, coverage, and CI

Unit tests run without PostgreSQL:

```powershell
go test -count=1 ./...
```

The PostgreSQL integration tests use cryptographically random schemas, apply migrations within each schema, and drop only that test schema during cleanup. They require a working `DB_PASSWORD` and permission to create schemas:

```powershell
$secure = Read-Host "wallet_app database password" -AsSecureString
$ptr = [Runtime.InteropServices.Marshal]::SecureStringToBSTR($secure)
try {
    $env:DB_PASSWORD = [Runtime.InteropServices.Marshal]::PtrToStringBSTR($ptr)
    $env:RUN_POSTGRES_INTEGRATION = "1"
    go test -count=1 -v ./...
} finally {
    $env:DB_PASSWORD = $null
    $env:RUN_POSTGRES_INTEGRATION = $null
    [Runtime.InteropServices.Marshal]::ZeroFreeBSTR($ptr)
    $secure.Dispose()
}
```

Coverage including PostgreSQL tests:

```powershell
$secure = Read-Host "wallet_app database password" -AsSecureString
$ptr = [Runtime.InteropServices.Marshal]::SecureStringToBSTR($secure)
try {
    $env:DB_PASSWORD = [Runtime.InteropServices.Marshal]::PtrToStringBSTR($ptr)
    $env:RUN_POSTGRES_INTEGRATION = "1"
    # Run after migrations; this includes integration tests only when the flag and password are set.
    go test -count=1 -coverpkg=./... -coverprofile=coverage.out ./...
    if ($LASTEXITCODE -ne 0) { throw "go test failed with exit code $LASTEXITCODE" }
    go tool cover -func=coverage.out
    if ($LASTEXITCODE -ne 0) { throw "go tool cover failed with exit code $LASTEXITCODE" }
} finally {
    $env:DB_PASSWORD = $null
    $env:RUN_POSTGRES_INTEGRATION = $null
    [Runtime.InteropServices.Marshal]::ZeroFreeBSTR($ptr)
    $secure.Dispose()
}
```

The `ci` workflow is configured for Go 1.24.0 and an ephemeral PostgreSQL 17.12 service. It runs dependency verification, formatting, golangci-lint, vet, build, PostgreSQL integration tests, ten repetitions of concurrency tests, Linux race tests, and coverage. The integration helper is configured to fail rather than skip when `CI` is set but `RUN_POSTGRES_INTEGRATION=1` is missing.

### Authenticated local verification — November 29, 2026

The consolidated `scripts/verify_local.ps1` run completed with **PASS: 15 checks**. The reported results were:

- All 20 top-level PostgreSQL integration tests passed.
- PostgreSQL concurrency tests passed 10 repeated runs.
- Overall statement coverage was 72.7%.
- Migration application and repeatability passed.
- Go module verification, formatting, vet, build, and the complete Go test suite passed.
- Wallet-lock timeout, rollback, and same-key retry passed.
- Parent request cancellation and connection-pool acquisition timeout/capacity release passed.
- Oversized idempotency-key rejection and unsupported wallet-ID validation passed.
- Live successful transfer, exact response replay, balanced ledger, and balance conservation passed.
- Live insufficient-funds failure and exact failure replay passed.

These are authenticated local results, not remote CI results. The local verification used Go 1.27.4 and PostgreSQL 17. Go 1.24.0 compatibility, remote GitHub Actions, golangci-lint, and the Linux race-detector job remain unverified.

### Review remediation

The review regression suite adds coverage for byte-based idempotency-key limits and pre-database rejection, terminal handling of NUL-containing wallet IDs, exact success/failure replay for changed payloads containing escaped NULs, bounded pool acquisition and wallet-lock waits, parent request cancellation, rollback/retry behavior, and force-close cancellation of active HTTP requests.

The authenticated run also confirmed the timeout-test fixture correction: the lock-timeout case checks its own `timeout-*` wallets, while parent-cancellation assertions use that test's `cancel-*` wallets. Existing migrations 000001 through 000009 were not modified.

The existing `sonarqube` workflow is preserved and depends on maintainer-controlled `SONAR_TOKEN` and `SONAR_HOST_URL` secrets and its configured self-hosted runner. Those secrets and remote workflow results are not part of this repository change; a maintainer must provision/approve them and check the actual GitHub result. No Sonar secrets are included in this repository.

## Assumptions and limitations

- The assignment is single-currency; amounts are integer minor units with no currency field.
- Wallets are provisioned outside this API. There are no authentication/authorization, wallet creation, balance, or history endpoints.
- Idempotency records are retained indefinitely; retention, key scoping, and cleanup policy are outside the assignment.
- The service uses stored wallet balances with a ledger; cross-table audit/reconciliation jobs are not included.
- A successful transfer requires the service transaction to write the balance changes, both ledger entries, final state, and idempotency response together.
- This assignment-focused service has not been production-hardened or independently security-certified.

## AI assistance disclosure

The disclosure is in [AI_DISCLOSURE.md](./AI_DISCLOSURE.md), with available Copilot user prompts in [copilot-prompts.md](./ai_disclosure/copilot-prompts.md) and remediation prompts recorded in [copilot-remediation-prompt.md](./ai_disclosure/copilot-remediation-prompt.md). It remains incomplete: the intended ChatGPT prompt source is not currently present, and two earlier Copilot attachment payloads are unavailable. Do not describe the available records as a complete transcript.

## Submit the assignment

The original template instructions request a pull request from `solution/<your-name>` into `main`. This solution is prepared on `solution/shailendra-sharma`; prepare its implementation PR using the repository's [pull request template](./.github/pull_request_template.md).
