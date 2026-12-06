package walletpersistancedb

// Values of accounts.status, as db/migrations/0006 allows them.
const (
	AccountStatusActive = "ACTIVE"
	AccountStatusFrozen = "FROZEN"
	AccountStatusClosed = "CLOSED"
)

// Values of transactions.status.
const (
	TransactionStatusPending   = "PENDING"
	TransactionStatusProcessed = "PROCESSED"
	TransactionStatusFailed    = "FAILED"
)

// Values of ledger_entries.entry_type.
const (
	EntryTypeDebit  = "DEBIT"
	EntryTypeCredit = "CREDIT"
)

// Postgres error code for a unique constraint violation.
const pgUniqueViolation = "23505"

// Column lists for SELECTs, in the order each scan function reads them.
const (
	accountColumns           = `account_id, customer_id, balance, currency, status, created_at`
	transactionColumns       = `transaction_id, source_account_id, destination_account_id, amount, currency, status, created_at, idempotency_key, failure_reason`
	ledgerTransactionColumns = `ledger_transaction_id, transaction_id, created_at`
	ledgerEntryColumns       = `ledger_entry_id, ledger_transaction_id, account_id, entry_type, amount, currency, created_at`
)
