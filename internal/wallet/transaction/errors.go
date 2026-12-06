package transaction

import "errors"

var (
	ErrMissingIdempotencyKey = errors.New("idempotency key is required")
	ErrIdempotencyKeyTooLong = errors.New("idempotency key must be at most 255 characters")
	ErrInvalidIdempotencyKey = errors.New("idempotency key must not contain control characters")
	ErrIdempotencyKeyReused  = errors.New("idempotency key was already used for a different transfer")
	ErrInvalidAmount         = errors.New("amount must be positive")
	ErrAmountTooLarge        = errors.New("amount must be at most 9223372036854775807")
	ErrSameAccount           = errors.New("source and destination are the same account")
	ErrAccountNotFound       = errors.New("account not found")
	ErrAccountNotActive      = errors.New("account is not active")
	ErrCurrencyMismatch      = errors.New("accounts have different currencies")
	ErrInsufficientFunds     = errors.New("insufficient funds")
	ErrBalanceLimitExceeded  = errors.New("transfer would take the destination balance over its limit")
	ErrTransferFailed        = errors.New("transfer failed") // retry of a FAILED transfer stored without a reason
	ErrTransferBusy          = errors.New("wallet is busy: retry the request with the same idempotency key")
)

// failureReasons maps each business-rule error to the code a FAILED transfer stores
// in failure_reason, so a retry gets back the error the first request got.
var failureReasons = map[error]string{
	ErrAccountNotActive:     failureReasonAccountNotActive,
	ErrCurrencyMismatch:     failureReasonCurrencyMismatch,
	ErrInsufficientFunds:    failureReasonInsufficientFunds,
	ErrBalanceLimitExceeded: failureReasonBalanceLimitExceeded,
}
