# Verification record

Verified locally on 2026-12-04 using Go 1.26.11 on macOS arm64 and an isolated PostgreSQL 14.23 cluster. This records observed results, not a claim that hosted CI or production deployment has run.

## Passing checks

- `make check`: format check, `go vet`, race-enabled unit tests, and race-enabled PostgreSQL integration tests all passed.
- Integration invocation: `go test -tags=integration -race -count=1 -coverpkg=./... -coverprofile=coverage/integration.out ./...`.
- Combined statement coverage: **85.5%**. Domain validation and balance decisions: **100%**; HTTP handler: **96.2%**; transfer service Create: **86.0%**; server run: **81.4%**. The executable's main wrapper and some defensive database/entropy/error branches remain uncovered; coverage is not claimed to be exhaustive.
- `go run golang.org/x/vuln/cmd/govulncheck@v1.10.0 ./...`: **No vulnerabilities found** with Go 1.26.11 and the resolved module graph.
- `go mod verify`: all modules verified.
- `go build ./cmd/server`: passed; the binary was written outside the repository.
- `docker compose config --quiet`: passed. Ruby YAML parsing also passed for Compose and both GitHub workflow files.
- Whitespace checks passed. At verification time, no files were staged and the solution branch contained no commits beyond origin/main.

Go caches were redirected to temporary directories in this environment. The test connection was a local disposable database on port 55432; no external or production database was used. The isolated PostgreSQL server was stopped after verification.

## Behavioral evidence

Real database tests verify successful transfers and exact balances; durable replay through a fresh pool/service; identical HTTP results despite JSON field reordering; payload conflicts; replayable insufficient-funds, missing-wallet, and overflow failures; maximum-int64 transfer amounts; simultaneous duplicate keys; simultaneous conflicting payloads; competing debits with insufficient aggregate funds; opposing-direction transfers; rollback after balance writes; deferred commit failure; cancellation releasing an idempotency claim; retryable lock timeout; rejected invalid state/ledger writes; immutable terminal history; and development seeds preserving balances.

The tests use separate pooled connections and check wallet reconciliation against opening balances and ledger totals. A server integration test verifies missing-schema startup failure, startup against the migrated database, a real HTTP transfer, and clean shutdown following context cancellation. Main connects SIGINT/SIGTERM to that cancellation through Go's standard signal package.

The lost-response case discards a completed result and retries through a new service/pool. It proves replay after a committed outcome, but does not inject an actual network partition during COMMIT. Unknown commit outcomes are handled conservatively by requiring retries with the same key.

## Resolved findings

- NUL identifiers were initially accepted by validation even though PostgreSQL text rejects them. A failing regression test was added, and validation now rejects them before persistence.
- Connection-refused and closed-connection errors were initially not classified as transient. Regression tests now verify retryable classification.
- The first vulnerability scan on the installed Go 1.26.4 toolchain reported 14 reachable standard-library vulnerabilities. The project and CI now require Go 1.26.11; the final scan is clean. The system Go installation was not replaced.

## Checks not executed

- Docker container startup and PostgreSQL 17 execution: the local Docker daemon was unavailable. Integration tests used installed PostgreSQL 14.23 instead. CI is configured to exercise PostgreSQL 17. The initial local verification preceded pushing; its results do not establish hosted CI status.
- SonarQube: upstream runner/project/secrets are organization-managed. No scan or quality-gate result is claimed.
- Postman workspace/collection execution: local CLI 1.74.0 crashed during `postman init --json` with `SecItemCopyMatching failed -50` (macOS Keychain) and a segmentation fault. `postman status --json` is unsupported in that CLI version. No Postman workspace result is claimed. Repository contract, saved HTTP examples, and executable Go HTTP tests are provided instead.

## Concurrency tests: requested rerun

On 2026-12-04, all four existing database concurrency scenarios were run 20 times each with race detection: **80 successful runs, zero failures, zero skips**. These cover concurrent duplicate keys, competing debits/overspending, opposing transfers, and concurrent conflicting payloads. Tests assert balances, one outcome per key, and ledger reconciliation.

```sh
go test -tags=integration -race -count=20 -timeout=120s \
  -run '^Test(ConcurrentDuplicates|ConcurrentOverspending|ConcurrentPayloadConflict|OpposingTransfers)$' \
  -json ./internal/transfer > coverage/concurrency.json
```

## Regression tests: requested rerun

The full unit and PostgreSQL integration suite was rerun without cached results: **27 top-level tests and 39 subtests passed, zero failures, zero skips**, with race detection. Combined statement coverage remains **85.5%**. Formatting and go vet also passed. This includes regression checks for NUL validation, transient connection classification, idempotency replay, failed/rolled-back transactions, seed balance preservation, and database invariants.

```sh
go test -tags=integration -race -count=1 -timeout=120s \
  -coverpkg=./... -coverprofile=coverage/integration.out \
  -json ./... > coverage/regression.json
```

Both invocations used the isolated PostgreSQL 14.23 test cluster and TEST_DATABASE_URL. Machine-readable reports are saved locally under ignored coverage/. The tests exercised application commit 7dd2fb3; subsequent changes only update disclosure and verification documentation. The test cluster was stopped after the rerun.

## Malformed Unicode validation fix

The new regression tests first reproduced the review finding: encoding/json replaced malformed Unicode and the service accepted the resulting identifiers. The HTTP handler now reads at most 4096 bytes, checks JSON syntax and raw UTF-8, and rejects unpaired or reversed surrogate escapes before decoding or invoking the service. Valid surrogate pairs, literal U+FFFD, and literal backslash-u text remain supported. Amount representation is unchanged.

Handler regression tests cover malformed values in all three identifier fields. A real PostgreSQL HTTP test proves rejected keys reserve no idempotency record and move no funds, while valid equivalent Unicode encodings replay the same result.

The complete unit/integration suite passed with race detection and uncached results; machine-readable output is in ignored coverage/unicode-fix.json. Combined coverage is **86.9%**, with **100%** coverage of the Unicode validator. A 3-second, two-worker fuzz run completed **45,759 executions** without failure. Formatting, go vet, and golangci-lint with integration build tags passed with zero issues. The earlier response-body close warning in the integration helper is also fixed locally. This verification preceded the local commit. These changes have not been pushed.

## Audit hardening fixes

The API now rejects duplicate top-level members before typed decoding, including case variants and equivalent escaped names. Unit tests cover all request fields; a real database test confirms rejected inputs do not reserve keys or change balances.

The three weak database tests now assert the intended failures: immediate statement-time CHECK/foreign-key/uniqueness errors inside rollback-only transactions, SQLSTATE 55P03 for the database lock timeout, and immediate immutability rejection for otherwise valid metadata mutations. In isolated copies, removing the amount/self-transfer checks, disabling the lock timeout, and removing the immutability guards each caused the corresponding strengthened tests to fail. No mutation was applied to the project or development database.

Migration 002 installs statement-level BEFORE TRUNCATE guards on all four financial tables. Owner-issued truncation, CASCADE, and multi-table truncation fail before any rows disappear. Runtime setup/grant scripts provide a fresh non-owner login through a restricted privilege group. Integration tests execute the actual scripts with isolated role names, connect as the restricted login, exercise successful transfers/replay/business failures, and verify permission-denied errors for destructive or schema-changing operations. Privileged administrators can still deliberately drop/disable safeguards.

Final verification: **35 top-level tests and 162 subtests passed**, no failures/skips, with race detection and uncached execution. Statement coverage is **86.8%**. golangci-lint with integration build tags reports zero issues; formatting, go vet, and whitespace checks pass. Reports are under ignored coverage/hardening.json and coverage/hardening.out. Existing databases must apply migration 002 and provision runtime credentials separately; this verification preceded the local commit. These changes have not been pushed or applied to the user's development database.

## Before submission

Review the implementation and this record, including Rahul's supplied personal AI-usage statement in AI_USAGE.md, and append later user prompts before final evaluation. The implementation has been committed and pushed, and PR #237 is open against upstream main.
