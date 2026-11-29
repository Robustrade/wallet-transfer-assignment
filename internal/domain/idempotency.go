package domain

import (
	"errors"
	"time"
)

// ErrIdempotencyKeyReused means a key arrived again with a different
// request fingerprint. The original outcome stands; nothing is executed.
var ErrIdempotencyKeyReused = errors.New("idempotency key reused with a different request")

// IdempotencyRecord is the stored outcome for one idempotency key. A retry
// with the same key and RequestHash gets ResponseStatus and ResponseBody
// back unchanged.
type IdempotencyRecord struct {
	Key            string
	RequestHash    string
	ResponseStatus int
	ResponseBody   []byte // JSON, replayed byte for byte
	TransferID     string // "" when the outcome created no transfer
	CreatedAt      time.Time
}
