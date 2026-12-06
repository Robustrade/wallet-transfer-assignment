# Test Report: Wallet Transfer Service

This report is generated from the latest full run of the test suite. It lists every test with its result, and the errors that run found.

## Latest run

| | |
|---|---|
| **Run started** | 2026-12-06 16:59:57 IST (UTC+0530) |
| **Run finished** | 2026-12-06 17:00:02 IST (UTC+0530) |
| **Commit** | `6e929de` on `solution/saisurya` |
| **Command** | `go test -race -count=1 ./...` |
| **Go** | go1.25.0 |
| **PostgreSQL** | 17.12 (Homebrew) (`wallet_test`; each test package builds its own schema from `db/migrations`) |
| **Platform** | macOS 26.6.2, arm64 |
| **Result** | ✅ PASS (exit code 0) |

### Summary

| | Total | Passed | Failed | Skipped |
|---|---|---|---|---|
| Test functions | 39 | 39 | 0 | 0 |
| Subtests | 69 | 69 | 0 | 0 |
| **All** | **108** | **108** | **0** | **0** |

| Package | Result | Time |
|---|---|---|
| `cmd/wallet-transfer-app` | no test files | – |
| `internal/config` | PASS | 1.19s |
| `internal/database` | PASS | 1.32s |
| `internal/models` | no test files | – |
| `internal/router` | PASS | 1.51s |
| `internal/testdb` | no test files | – |
| `internal/wallet-persistance-db` | PASS | 1.82s |
| `internal/wallet/transaction` | PASS | 3.69s |

## Errors found

**None.** The latest run found:

- **0 failures.** Every test function and subtest passed.
- **0 data races.** The race detector (`-race`) reported nothing.
- **0 panics.**
- **0 skipped tests.** Every database test ran against Postgres.

Earlier runs did find bugs; all are fixed. Those runs are recorded in [documentation.md](documentation.md), sections 7.4 and 8, and in [transcripts/SUMMARY.md](transcripts/SUMMARY.md).

## Checklist

`[x]` means the test passed in the latest run. Subtests are listed under their test, with the names Go gives them (spaces become `_`).

### Service: transfers, ledger, idempotency, states, concurrency, timeouts (real Postgres) (`internal/wallet/transaction`)

#### [schema_test.go](internal/wallet/transaction/schema_test.go)

- [x] `TestLedger_IsAppendOnlyAfterCommit` (PASS, 0.02s, 7 subtests)
  - [x] `add_a_third_entry`
  - [x] `change_a_ledger_transaction`
  - [x] `change_an_entry's_amount`
  - [x] `delete_a_ledger_transaction`
  - [x] `delete_an_entry`
  - [x] `give_a_FAILED_transfer_a_ledger`
  - [x] `move_an_entry_to_another_wallet`
- [x] `TestWallet_StatusAndCurrencyMustBeValid` (PASS, 0.01s, 6 subtests)
  - [x] `change_to_an_unknown_status`
  - [x] `create_with_currency_of_two_letters`
  - [x] `create_with_currency_with_a_digit`
  - [x] `create_with_lower-case_currency`
  - [x] `create_with_lower-case_status`
  - [x] `create_with_unknown_status`
- [x] `TestLedger_UnbalancedTransferCannotCommit` (PASS, 0.03s, 11 subtests)
  - [x] `FAILED_transfer_with_a_ledger`
  - [x] `a_third_entry`
  - [x] `credit_in_another_currency`
  - [x] `credit_larger_than_the_debit`
  - [x] `credit_only`
  - [x] `credit_smaller_than_the_debit`
  - [x] `debit_only`
  - [x] `legs_equal_but_not_the_transfer`
  - [x] `legs_on_the_wrong_wallets`
  - [x] `no_ledger`
  - [x] `two_debits`

#### [timeouts_test.go](internal/wallet/transaction/timeouts_test.go)

- [x] `TestTimeout_LockWaitIsCutShortAndRetrySucceeds` (PASS, 0.33s)
- [x] `TestTimeout_SlowStatementIsCancelledAndRetrySucceeds` (PASS, 0.35s)
- [x] `TestTimeout_StalledTransactionReleasesItsLocks` (PASS, 0.42s)

#### [transfer_test.go](internal/wallet/transaction/transfer_test.go)

- [x] `TestTransfer_MovesMoneyBetweenWallets` (PASS, 0.03s)
- [x] `TestTransfer_RejectedTransfersHaveNoSideEffects` (PASS, 0.17s, 10 subtests)
  - [x] `amount_above_the_largest_storable_amount`
  - [x] `currency_mismatch`
  - [x] `destination_balance_would_exceed_the_largest_storable_balance`
  - [x] `destination_wallet_closed`
  - [x] `destination_wallet_does_not_exist`
  - [x] `insufficient_funds`
  - [x] `same_source_and_destination`
  - [x] `source_wallet_does_not_exist`
  - [x] `source_wallet_frozen`
  - [x] `zero_amount`
- [x] `TestTransfer_IsAtomicWhenAStepFailsMidway` (PASS, 0.02s)
- [x] `TestLedger_TransferWritesOneDebitAndOneCredit` (PASS, 0.01s)
- [x] `TestLedger_StaysConsistentUnderConcurrentRandomTransfers` (PASS, 0.29s)
- [x] `TestIdempotency_RetryReturnsOriginalResultWithoutTransferringAgain` (PASS, 0.01s)
- [x] `TestIdempotency_ConcurrentDuplicatesExecuteOnce` (PASS, 0.02s)
- [x] `TestIdempotency_RetryOfFailedTransferStaysFailed` (PASS, 0.01s)
- [x] `TestIdempotency_KeyReusedForDifferentTransferIsRejected` (PASS, 0.01s)
- [x] `TestIdempotency_MissingKeyIsRejected` (PASS, 0.01s)
- [x] `TestIdempotency_InvalidKeyIsRejected` (PASS, 0.04s, 6 subtests)
  - [x] `256_characters`
  - [x] `256_multi-byte_characters`
  - [x] `NUL_character`
  - [x] `only_spaces`
  - [x] `only_whitespace`
  - [x] `other_control_character`
- [x] `TestIdempotency_LongestKeyIsAccepted` (PASS, 0.02s)
- [x] `TestTransferState_SuccessfulTransferEndsProcessed` (PASS, 0.01s)
- [x] `TestTransferState_RejectedTransferEndsFailed` (PASS, 0.01s)
- [x] `TestTransferState_BalanceLimitEndsFailed` (PASS, 0.01s)
- [x] `TestTransferState_FinalStatesCannotChange` (PASS, 0.01s)
- [x] `TestConcurrency_NoDoubleSpending` (PASS, 0.06s)
- [x] `TestConcurrency_OppositeDirectionTransfersDoNotDeadlock` (PASS, 0.09s)

### HTTP API (`internal/router`)

#### [handler_test.go](internal/router/handler_test.go)

- [x] `TestMakeTransfer_MapsServiceErrorsToStatusCodes` (PASS, 0.00s, 16 subtests)
  - [x] `account_is_not_active`
  - [x] `account_not_found`
  - [x] `accounts_have_different_currencies`
  - [x] `amount_must_be_at_most_9223372036854775807`
  - [x] `amount_must_be_positive`
  - [x] `connection_refused`
  - [x] `idempotency_key_is_required`
  - [x] `idempotency_key_must_be_at_most_255_characters`
  - [x] `idempotency_key_must_not_contain_control_characters`
  - [x] `idempotency_key_was_already_used_for_a_different_transfer`
  - [x] `insufficient_funds`
  - [x] `lock_wallet:_account_not_found`
  - [x] `source_and_destination_are_the_same_account`
  - [x] `transfer_failed`
  - [x] `transfer_would_take_the_destination_balance_over_its_limit`
  - [x] `wallet_is_busy:_retry_the_request_with_the_same_idempotency_key`
- [x] `TestMakeTransfer_BusyAsksClientToRetry` (PASS, 0.00s)
- [x] `TestMakeTransfer_HidesUnexpectedErrors` (PASS, 0.00s)
- [x] `TestMakeTransfer_PassesRequestAndReturnsResponse` (PASS, 0.00s)
- [x] `TestMakeTransfer_InvalidBodyNeverReachesService` (PASS, 0.00s)

#### [router_test.go](internal/router/router_test.go)

- [x] `TestPostTransfers_CreatesTransfer` (PASS, 0.01s)
- [x] `TestPostTransfers_RetryReturnsOriginalResponse` (PASS, 0.01s)
- [x] `TestPostTransfers_RejectsInvalidRequests` (PASS, 0.01s, 13 subtests)
  - [x] `NUL_in_idempotency_key`
  - [x] `account_id_is_not_a_UUID`
  - [x] `amount_above_the_bigint_range`
  - [x] `blank_idempotency_key`
  - [x] `idempotency_key_too_long`
  - [x] `malformed_JSON`
  - [x] `missing_amount`
  - [x] `missing_destination_account_id`
  - [x] `missing_idempotency_key`
  - [x] `missing_source_account_id`
  - [x] `negative_amount`
  - [x] `same_wallet`
  - [x] `zero_amount`

### Settings (`internal/config`)

#### [config_test.go](internal/config/config_test.go)

- [x] `TestLoad_HTTPTimeoutsHaveDefaults` (PASS, 0.00s)
- [x] `TestLoad_HTTPTimeoutsFromEnvironment` (PASS, 0.00s)
- [x] `TestLoad_InvalidHTTPTimeoutIsAnError` (PASS, 0.00s)
- [x] `TestLoad_DBTimeoutsHaveDefaults` (PASS, 0.00s)
- [x] `TestLoad_DBTimeoutsFromEnvironment` (PASS, 0.00s)

### Connection pool (`internal/database`)

#### [postgres_test.go](internal/database/postgres_test.go)

- [x] `TestNewPostgresPool_SetsSessionTimeouts` (PASS, 0.02s)

### Repository (`internal/wallet-persistance-db`)

#### [errors_test.go](internal/wallet-persistance-db/errors_test.go)

- [x] `TestIsTimeout` (PASS, 0.00s)

## How to reproduce

```bash
make test                        # creates wallet_test if missing, then go test -count=1 ./...
go test -race -count=1 ./...     # the command this report was generated from
```

The database tests need a reachable Postgres at `TEST_DATABASE_URL` (default `postgres://localhost:5432/wallet_test?sslmode=disable`). If none is reachable, the test packages fail rather than skip.
