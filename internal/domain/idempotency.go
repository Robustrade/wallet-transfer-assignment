package domain

import "fmt"

// MaxIdempotencyKeyLength matches idempotency_records.idempotent_key VARCHAR(100).
const MaxIdempotencyKeyLength = 100

// ValidateIdempotencyKey returns an error wrapping ErrInvalidInput when key is empty
// or longer than MaxIdempotencyKeyLength.
func ValidateIdempotencyKey(key string) error {
	if key == "" {
		return fmt.Errorf("%w: idempotencyKey is required", ErrInvalidInput)
	}
	if len(key) > MaxIdempotencyKeyLength {
		return fmt.Errorf("%w: idempotencyKey must be at most %d characters", ErrInvalidInput, MaxIdempotencyKeyLength)
	}
	return nil
}

// IdempotencyRecord stores the outcome of one idempotency key. A record is created
// (claimed) with no response, then completed in the same transaction as the transfer.
type IdempotencyRecord struct {
	Key         string
	RequestHash string

	// ResponseStatus, ResponseBody and TransferID are nil or empty until the record is completed.
	ResponseStatus *int
	ResponseBody   []byte
	TransferID     *int64
}

// Completed reports whether a response has been stored for this key.
func (r *IdempotencyRecord) Completed() bool {
	return r.ResponseStatus != nil
}
