package domain

import "errors"

var (
	ErrInvalidIdempotencyKey      = errors.New("invalid idempotency key")
	ErrInvalidWalletID            = errors.New("invalid wallet ID")
	ErrNegativeBalance            = errors.New("wallet balance cannot be negative")
	ErrSameWallet                 = errors.New("source and destination wallets must differ")
	ErrInvalidAmount              = errors.New("amount must be greater than zero")
	ErrInvalidTransfer            = errors.New("invalid transfer")
	ErrInvalidStateTransition     = errors.New("invalid transfer state transition")
	ErrInvalidLedgerEntry         = errors.New("invalid ledger entry")
	ErrInvalidIdempotencyRecord   = errors.New("invalid idempotency record")
	ErrIdempotencyRecordCompleted = errors.New("idempotency record is already completed")
)
