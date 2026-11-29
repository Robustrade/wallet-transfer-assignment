package domain

import "errors"

var (
	ErrWalletNotFound   = errors.New("wallet not found")
	ErrTransferNotFound = errors.New("transfer not found")

	// ErrUnavailable means the operation did not take effect and is safe to
	// retry: a lock wait or statement timed out, the database connection
	// failed, or transient conflicts persisted after the built-in retries.
	ErrUnavailable = errors.New("temporarily unavailable")
)
