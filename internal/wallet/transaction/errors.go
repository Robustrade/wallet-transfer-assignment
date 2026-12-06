package transaction

import "errors"

var (
	ErrMissingIdempotencyKey = errors.New("idempotency key is required")
	ErrIdempotencyKeyReused  = errors.New("idempotency key was already used for a different transfer")
	ErrInvalidAmount         = errors.New("amount must be positive")
	ErrSameAccount           = errors.New("source and destination are the same account")
	ErrAccountNotFound       = errors.New("account not found")
	ErrAccountNotActive      = errors.New("account is not active")
	ErrCurrencyMismatch      = errors.New("accounts have different currencies")
	ErrInsufficientFunds     = errors.New("insufficient funds")
	ErrTransferFailed        = errors.New("transfer failed") // retry of a FAILED transfer stored without a reason
)

// failureReasons maps each business-rule error to the code a FAILED transfer stores
// in failure_reason, so a retry gets back the error the first request got.
var failureReasons = map[error]string{
	ErrAccountNotActive:  failureReasonAccountNotActive,
	ErrCurrencyMismatch:  failureReasonCurrencyMismatch,
	ErrInsufficientFunds: failureReasonInsufficientFunds,
}
