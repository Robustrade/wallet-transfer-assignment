package transaction

// Codes stored in transactions.failure_reason. db/migrations/0003 lists them too.
const (
	failureReasonAccountNotActive  = "ACCOUNT_NOT_ACTIVE"
	failureReasonCurrencyMismatch  = "CURRENCY_MISMATCH"
	failureReasonInsufficientFunds = "INSUFFICIENT_FUNDS"
)
