// Package domain holds the wallet-transfer business rules. It has no
// knowledge of HTTP or the database, so every rule here is unit-testable.
package domain

import (
	"errors"
	"math"
)

// Amount is a strictly positive quantity of money in minor units
// (for example cents). Balances are plain int64 because the SYSTEM
// funding wallet is allowed to go negative.
type Amount int64

var (
	ErrInvalidAmount = errors.New("amount must be a positive integer in minor units")
	ErrOverflow      = errors.New("balance would overflow int64")
)

// NewAmount validates v as a transfer amount.
func NewAmount(v int64) (Amount, error) {
	if v <= 0 {
		return 0, ErrInvalidAmount
	}
	return Amount(v), nil
}

// Int64 returns the amount in minor units.
func (a Amount) Int64() int64 { return int64(a) }

// addToBalance returns balance+a, or ErrOverflow if the result does not fit.
func addToBalance(balance int64, a Amount) (int64, error) {
	if a <= 0 {
		return 0, ErrInvalidAmount
	}
	if balance > 0 && int64(a) > math.MaxInt64-balance {
		return 0, ErrOverflow
	}
	return balance + int64(a), nil
}

// subtractFromBalance returns balance-a, or ErrOverflow if the result does not fit.
func subtractFromBalance(balance int64, a Amount) (int64, error) {
	if a <= 0 {
		return 0, ErrInvalidAmount
	}
	if balance < 0 && balance < math.MinInt64+int64(a) {
		return 0, ErrOverflow
	}
	return balance - int64(a), nil
}
