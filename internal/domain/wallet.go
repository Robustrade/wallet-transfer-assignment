package domain

import (
	"fmt"
	"math"
)

// Wallet is an existing account, identified by ID only. Balance is in minor units
// (integers, never floats) and must never be negative (schema CHECK balance >= 0).
type Wallet struct {
	ID      string
	Balance int64
}

// Debit subtracts amount from the balance.
// It returns ErrInsufficientFunds when Balance < amount, and leaves Balance unchanged.
func (w *Wallet) Debit(amount int64) error {
	if amount <= 0 {
		return fmt.Errorf("%w: amount must be positive", ErrInvalidInput)
	}
	if w.Balance < amount {
		return ErrInsufficientFunds
	}
	w.Balance -= amount
	return nil
}

// Credit adds amount to the balance. It returns an error wrapping ErrInvalidInput when
// amount is not positive or the balance would exceed math.MaxInt64, and leaves Balance unchanged.
func (w *Wallet) Credit(amount int64) error {
	if amount <= 0 {
		return fmt.Errorf("%w: amount must be positive", ErrInvalidInput)
	}
	if w.Balance > math.MaxInt64-amount {
		return fmt.Errorf("%w: balance would exceed the maximum", ErrInvalidInput)
	}
	w.Balance += amount
	return nil
}
