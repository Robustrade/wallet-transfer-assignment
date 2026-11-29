# Review-remediation prompt

The review-remediation request body below was recorded verbatim from the current Copilot SDK conversation; surrounding conversation metadata and attachment wrappers are omitted. No unavailable earlier prompts or attachment contents have been reconstructed.

---

Act as a senior Go and PostgreSQL backend engineer.

The Wallet Transfer Service implementation has already been submitted through upstream PR #227:

[Robustrade/wallet-transfer-assignment#227](https://github.com/Robustrade/wallet-transfer-assignment/pull/227)

GitHub Copilot automated review has identified four medium-severity issues. Address all four findings through targeted, production-quality fixes and regression tests.

Work on the existing branch:

`solution/shailendra-sharma`

Do not create a new branch or pull request.

## 1. Initial inspection

- Verify the current branch and working tree.
- Read ASSIGNMENT.md, APPROACH.md, README.md, and the relevant implementation and test files.
- Inspect the current configuration, HTTP handler, service, repository, transaction cleanup, migration runner, and server shutdown behavior.
- Validate each review finding against the actual implementation before making changes.
- Preserve existing assignment requirements and successful transfer behavior.

## 2. Fix HTTP shutdown cancellation

Review comment:
https://github.com/Robustrade/wallet-transfer-assignment/pull/227#discussion_r4728242859

Affected file:
`cmd/server/main.go`

Requirements:

- Preserve graceful shutdown as the primary shutdown mechanism.
- If graceful shutdown fails or exceeds its configured timeout, force-close the HTTP server.
- Ensure active request contexts are cancelled.
- Ensure cancelled transactions are rolled back and database connections are released.
- Inspect transaction cleanup to ensure rollback does not depend on an already-cancelled request context.
- Use a bounded cleanup context where necessary.
- Preserve meaningful shutdown errors and structured logging.
- Add a regression test demonstrating that an active blocked request is cancelled when graceful shutdown times out.
- Verify that database pool cleanup does not wait indefinitely.

## 3. Fix oversized idempotency keys

Review comment:
https://github.com/Robustrade/wallet-transfer-assignment/pull/227#discussion_r4728242874

Affected file:
`internal/domain/transfer.go`

Requirements:

- Introduce a documented maximum idempotency key length of 255 bytes.
- Validate byte length rather than Unicode character count.
- Preserve existing missing and whitespace-only key validation.
- Reject embedded NUL characters in idempotency keys because PostgreSQL TEXT cannot represent them.
- Return HTTP 400 for invalid or oversized keys before database access.
- Do not truncate, normalize, or silently modify valid keys.
- Preserve existing idempotency semantics.
- Consider a database-level constraint if compatible with existing records and migration requirements.
- Add boundary tests for 255 bytes, 256 bytes, multibyte Unicode, embedded NUL characters, and approximately 4 KiB incompressible keys.
- Verify rejected requests create no financial or idempotency side effects.

## 4. Fix JSONB idempotency replay failure

Review comment:
https://github.com/Robustrade/wallet-transfer-assignment/pull/227#discussion_r4728242892

Affected file:
`internal/repository/transfer_tx.go`

Current problem:

The JSONB conversion can fail before ON CONFLICT resolves an existing idempotency key. A duplicate request containing an escaped Unicode NUL character in a changed wallet ID may incorrectly return HTTP 503 instead of replaying the original stored response.

Requirements:

- Preserve the assignment requirement that an existing idempotency key returns its original stored HTTP status and response body, regardless of changed transfer details in a structurally decodable request.
- Ensure payload persistence cannot fail because of JSONB restrictions before duplicate-key resolution.
- Evaluate PostgreSQL JSON, TEXT, or BYTEA storage and choose the simplest correct representation.
- Explain the selected representation and migration implications.
- If a schema change is necessary, add a new sequential migration. Do not modify previously applied migrations or their checksums.
- Validate unsupported wallet ID characters only after idempotency resolution.
- For a new key containing unsupported wallet ID characters, persist a deterministic terminal validation failure without attempting invalid PostgreSQL TEXT operations.
- Preserve concurrent same-key correctness.
- Do not introduce a SELECT-then-INSERT race.
- Preserve exact HTTP response replay and transaction atomicity.

Add PostgreSQL-backed regression tests covering:

- Successful transfer followed by the same key with a changed wallet ID containing an escaped Unicode NUL.
- Exact original HTTP status and response body replay.
- Durable terminal failure followed by a changed payload containing an escaped Unicode NUL.
- New key containing an unsupported wallet ID character.
- Concurrent same-key requests with different payloads.
- No duplicate transfers, ledger entries, or balance changes.

## 5. Bound transaction processing time

Review comment:
https://github.com/Robustrade/wallet-transfer-assignment/pull/227#discussion_r4728242900

Affected file:
`internal/service/transfer.go`

Requirements:

- Introduce a configurable transfer processing timeout, with a reasonable documented default such as 10 seconds.
- Use a bounded context before acquiring a database connection or beginning a transaction.
- Preserve cancellation and earlier deadlines from the parent request context.
- Ensure the timeout covers pool acquisition, idempotency reservation waits, wallet row locks, SQL execution, and transaction completion.
- Ensure cancelled transactions are safely rolled back and connections are released.
- Preserve the existing retryable HTTP 503 behavior for infrastructure failures and uncertain outcomes.
- Do not persist transient timeout failures as terminal business failures.
- Preserve safe retry behavior using the same idempotency key.
- Update environment configuration, configuration tests, `.env.example`, and README.md.

Add PostgreSQL-backed regression tests covering:

- A wallet row lock held by another transaction.
- Transfer processing timeout within a bounded duration.
- No partial balance changes or ledger entries.
- No committed incomplete idempotency reservation.
- Successful retry with the same key after the blocking transaction releases its lock.
- Connection pool acquisition timeout and connection release.
- Parent context cancellation.

Use deterministic synchronization and bounded test contexts. Avoid flaky sleep-based concurrency tests.

## 6. Regression verification

Follow a test-first approach where practical.

Run:

- gofmt
- go mod verify
- go vet ./...
- go build ./...
- go test ./...
- git diff --check

Run the complete authenticated PostgreSQL verification suite using:

`powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\scripts\verify_local.ps1`

If database credentials are required, request secure interactive input. Never print, store, or commit credentials.

Verify:

- Existing tests still pass.
- All new regression tests pass.
- Existing migration checksums remain unchanged.
- New migrations apply successfully and are repeatable.
- Exact idempotency replay remains correct.
- Financial invariants remain intact.
- Repeated concurrency tests pass.
- Live API verification passes.

Do not claim that unavailable or skipped checks have passed.

## 7. Documentation and AI disclosure

Update relevant documentation to describe:

- Idempotency key byte-length limit.
- Unsupported character validation.
- Request processing timeout.
- Graceful shutdown fallback.
- Any new migration and payload representation.
- Regression tests and actual verification results.

Record this review-remediation prompt in the available AI assistance records.

Preserve accurate disclosure of ChatGPT and GitHub Copilot usage. Do not fabricate missing prompts, transcripts, or verification results.

## 8. Scope restrictions

- Do not redesign the application.
- Do not introduce unnecessary dependencies.
- Do not change unrelated assignment requirements.
- Do not modify previously applied migration files.
- Do not weaken financial correctness or idempotency guarantees.
- Do not modify upstream repository settings.
- Do not create temporary ZIP files.
- Do not commit or push automatically.
- Do not resolve GitHub review conversations automatically.

## 9. Final report

After implementation and verification, provide:

1. Root cause of each review finding.
2. Exact fix implemented for each finding.
3. Files created or modified.
4. New migration details, if applicable.
5. Regression tests added.
6. Actual verification results and coverage.
7. Remaining limitations or unverified checks.
8. Git diff summary.
9. Recommended commit commands.
10. Suggested individual replies to all four GitHub review comments.

Stop after providing the report and wait for my approval before committing or pushing.

Begin implementation now.

---

## Investigation follow-up prompt

The following user prompt was recorded verbatim from the follow-up conversation.

The authenticated PostgreSQL verification script failed with the following output:

[FAIL] Complete Go tests and coverage failed with exit code 1.
Verification FAILED. Passed checks before failure: 7.

Investigate and fix the failure.

- Inspect the verification script and identify the exact failing test.
- Review the available terminal output.
- Identify whether the failure is related to migration 000010, PostgreSQL integration tests, timeout handling, JSONB-to-BYTEA conversion, or another regression.
- Fix the actual root cause without weakening or skipping tests.
- Preserve all four review-remediation fixes.
- Do not modify previously applied migrations.
- Do not expose database credentials.
- Run the relevant tests again.
- If authenticated verification requires interactive input, ask me to run the script manually.
- Report the exact root cause, changes made, and actual verification results.
- Do not commit or push any changes.
Proceed with investigation now.

The authenticated PostgreSQL verification script has now been executed successfully against the running local PostgreSQL instance, but one integration test failed.

Actual failure:

---
FAIL: TestPostgresTransferTimeoutRollsBackWalletLockWaitAndAllowsRetry (0.57s)

transfer_timeout_test.go:58: read wallet "cancel-source" balance: no rows in result set
---

Investigate the exact failure in `tests/integration/transfer_timeout_test.go`.

Specifically:

- Inspect line 58 and the surrounding test setup.
- Check whether `cancel-source` belongs to a different test case.
- Compare seeded wallet IDs with balance assertions, lock acquisition, transfer requests, and retry assertions.
- Check transaction visibility and fixture initialization.
- Correct the actual root cause.
- Do not simply create a missing wallet to satisfy an incorrect assertion.
- Preserve all timeout, rollback, retry, balance, ledger, and idempotency assertions.
- Do not weaken, remove, or skip any regression tests.
- Review the other newly added integration tests for similar fixture or assertion mismatches.
- Preserve all four review-remediation fixes.
- Run gofmt, go vet, go build, go test, and git diff --check.
- Update the AI assistance prompt record.
Once the fix is ready, ask me to rerun the authenticated PowerShell verification script manually.

Report the exact root cause and files changed.

Do not commit or push.

Proceed now.

## Final submission preparation and verification results

Authenticated PostgreSQL verification has now completed successfully.

Actual verification results:

- Verification PASS: 15 checks completed.
- All 20 top-level PostgreSQL integration tests passed.
- PostgreSQL concurrency tests passed across 10 repeated runs.
- Overall statement coverage: 72.7%.
- Migration application and repeatability passed.
- Wallet lock timeout, rollback, and retry passed.
- Parent context cancellation passed.
- Connection pool acquisition timeout and capacity release passed.
- Oversized idempotency key rejection passed.
- Unsupported wallet ID validation passed.
- Live API successful transfer, exact response replay, balanced ledger, and conserved balances passed.
- Live API insufficient-funds failure and exact failure replay passed.

Perform the final submission preparation:

1. Update README.md and relevant verification documentation with these actual results.
2. Update the AI disclosure and remediation prompt records accurately.
3. Remove outdated statements that authenticated PostgreSQL verification remains pending.
4. Preserve the disclosure of unavailable historical AI prompt records.
5. Correct any misleading claim that previously stored keys exceeding 255 bytes remain replayable through the new API validation.
6. Verify that previously applied migration files 000001 through 000009 remain unchanged.
7. Review the complete diff for unrelated changes, credentials, generated artifacts, and whitespace issues.
8. Run git diff --check and git status --short --branch.
9. Prepare four individual GitHub review replies reflecting the successful verification.
10. Provide the final change summary and recommended commit commands.
Do not modify production logic unless a genuine defect is identified. Report any such defect before changing it.

Do not claim remote CI, Linux race detector, or other unexecuted checks have passed.

Do not commit, push, create

The received message ends at "Do not commit, push, create"; no continuation was available and none has been reconstructed.
