package transaction

import "math"

// Codes stored in transactions.failure_reason. db/migrations/0004 lists them too.
const (
	failureReasonAccountNotActive     = "ACCOUNT_NOT_ACTIVE"
	failureReasonCurrencyMismatch     = "CURRENCY_MISMATCH"
	failureReasonInsufficientFunds    = "INSUFFICIENT_FUNDS"
	failureReasonBalanceLimitExceeded = "BALANCE_LIMIT_EXCEEDED"
)

// Limits set by the columns the values are stored in, checked before the database
// sees them so that a value it cannot store gets a 4xx instead of a database error.
const (
	maxIdempotencyKeyLength = 255           // transactions.idempotency_key is varchar(255): characters, not bytes
	maxAmount               = math.MaxInt64 // transactions.amount and accounts.balance are bigint
)
