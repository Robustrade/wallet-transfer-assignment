package entity

import "errors"

var (
	ErrInvalidRequest  = errors.New("invalid transfer request")
	ErrWalletMissing   = errors.New("wallet not found")
	ErrKeyConflict     = errors.New("idempotency key reused with different request")
	ErrBalanceOverflow = errors.New("recipient balance exceeds supported range")
	ErrUnavailable     = errors.New("transfer outcome unavailable")
)

const InsufficientFunds = "INSUFFICIENT_FUNDS"
