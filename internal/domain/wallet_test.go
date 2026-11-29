package domain

import (
	"errors"
	"math"
	"strings"
	"testing"
)

func TestWalletID_Valid(t *testing.T) {
	valid := []WalletID{"wallet_1", "W", "a-b_C9", WalletID(strings.Repeat("x", 64))}
	invalid := []WalletID{"", " ", "wallet 1", "wallet/1", "wället", WalletID(strings.Repeat("x", 65)), "w\n"}
	for _, id := range valid {
		if !id.Valid() {
			t.Errorf("%q should be valid", id)
		}
	}
	for _, id := range invalid {
		if id.Valid() {
			t.Errorf("%q should be invalid", id)
		}
	}
}

func TestCurrency_Valid(t *testing.T) {
	for _, c := range []Currency{"USD", "EUR", "INR"} {
		if !c.Valid() {
			t.Errorf("%q should be valid", c)
		}
	}
	for _, c := range []Currency{"", "usd", "US", "USDT", "U$D"} {
		if c.Valid() {
			t.Errorf("%q should be invalid", c)
		}
	}
}

func TestWallet_Debit(t *testing.T) {
	tests := []struct {
		name        string
		wallet      Wallet
		amount      Amount
		wantBalance int64
		wantErr     error
	}{
		{"debits part of the balance", Wallet{Kind: WalletKindUser, Balance: 1000}, 300, 700, nil},
		{"debits exactly the balance to zero", Wallet{Kind: WalletKindUser, Balance: 100}, 100, 0, nil},
		{"one more than the balance is insufficient", Wallet{Kind: WalletKindUser, Balance: 100}, 101, 100, ErrInsufficientFunds},
		{"empty user wallet is insufficient", Wallet{Kind: WalletKindUser, Balance: 0}, 1, 0, ErrInsufficientFunds},
		{"system wallet may go negative", Wallet{Kind: WalletKindSystem, Balance: 0}, 500, -500, nil},
		{"system wallet cannot overflow below min", Wallet{Kind: WalletKindSystem, Balance: math.MinInt64}, 1, math.MinInt64, ErrOverflow},
		{"zero amount is rejected", Wallet{Kind: WalletKindUser, Balance: 100}, 0, 100, ErrInvalidAmount},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := tt.wallet
			err := w.Debit(tt.amount)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("Debit error = %v, want %v", err, tt.wantErr)
			}
			if w.Balance != tt.wantBalance {
				t.Fatalf("balance = %d, want %d", w.Balance, tt.wantBalance)
			}
		})
	}
}

func TestWallet_Credit(t *testing.T) {
	tests := []struct {
		name        string
		wallet      Wallet
		amount      Amount
		wantBalance int64
		wantErr     error
	}{
		{"credits an empty wallet", Wallet{Balance: 0}, 250, 250, nil},
		{"credits a negative system wallet", Wallet{Kind: WalletKindSystem, Balance: -1000}, 1000, 0, nil},
		{"overflow is rejected and balance kept", Wallet{Balance: math.MaxInt64}, 1, math.MaxInt64, ErrOverflow},
		{"negative amount is rejected", Wallet{Balance: 5}, -5, 5, ErrInvalidAmount},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := tt.wallet
			err := w.Credit(tt.amount)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("Credit error = %v, want %v", err, tt.wantErr)
			}
			if w.Balance != tt.wantBalance {
				t.Fatalf("balance = %d, want %d", w.Balance, tt.wantBalance)
			}
		})
	}
}
