package domain

import "errors"

var (
	ErrWalletNotFound   = errors.New("wallet not found")
	ErrTransferNotFound = errors.New("transfer not found")

	// ErrUnavailable means the operation failed for a transient reason: a
	// lock wait or statement timed out, the database connection failed, or
	// conflicts persisted after the built-in retries. Usually nothing was
	// committed, but if the connection failed while waiting for COMMIT
	// to be acknowledged, the transaction may have committed. The outcome is
	// therefore unconfirmed; retrying with the same idempotency key is safe
	// either way, because a committed transfer is replayed.
	ErrUnavailable = errors.New("temporarily unavailable")
)
