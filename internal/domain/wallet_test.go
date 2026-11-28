package domain

import (
	"errors"
	"testing"
)

func TestWalletValidation(t *testing.T) {
	if err := (Wallet{ID: "wallet-a", Balance: 0}).Validate(); err != nil {
		t.Fatalf("valid wallet Validate() error = %v", err)
	}
	if err := (Wallet{ID: "wallet-a", Balance: -1}).Validate(); !errors.Is(err, ErrNegativeBalance) {
		t.Fatalf("negative balance Validate() error = %v, want %v", err, ErrNegativeBalance)
	}
}
