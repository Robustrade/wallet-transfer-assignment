// Package domain holds entities and business rules. It must not import
// database or HTTP packages, so it can be unit tested on its own.
package domain

import "errors"

var (
	// ErrInvalidInput means the request breaks a business rule (HTTP 400).
	ErrInvalidInput = errors.New("invalid input")

	// ErrWalletNotFound means a referenced wallet does not exist (HTTP 404).
	ErrWalletNotFound = errors.New("wallet not found")

	// ErrIdempotencyConflict means the key was reused with a different request body (HTTP 422).
	ErrIdempotencyConflict = errors.New("idempotency key reused with a different request")

	// ErrInsufficientFunds means the source balance is below the amount. The service
	// records a FAILED transfer and returns 402; this error is not a transport error.
	ErrInsufficientFunds = errors.New("insufficient funds")

	// ErrIdempotencyKeyExists is a persistence signal: a unique violation on claim
	// means another committed transaction already holds the key. The service turns
	// it into a replay or ErrIdempotencyConflict.
	ErrIdempotencyKeyExists = errors.New("idempotency key already exists")

	// ErrInvalidTransition means a state change is not allowed by the state machine.
	ErrInvalidTransition = errors.New("invalid transfer state transition")

	// ErrNotFound means a repository lookup found nothing.
	ErrNotFound = errors.New("not found")

	// ErrNotImplemented marks boilerplate stubs. Remove each use as its TODO is implemented.
	ErrNotImplemented = errors.New("not implemented")
)
