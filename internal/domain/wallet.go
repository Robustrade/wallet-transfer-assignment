package domain

import (
	"errors"
	"regexp"
	"time"
)

// WalletID identifies a wallet, e.g. "wallet_1".
type WalletID string

// Currency is an ISO-4217 code such as "USD".
type Currency string

// WalletKind separates customer wallets from the SYSTEM funding wallet.
type WalletKind string

const (
	WalletKindUser WalletKind = "USER"
	// WalletKindSystem is the funding wallet: money enters the ledger by a
	// transfer out of it, so it is the only wallet allowed to go negative.
	WalletKindSystem WalletKind = "SYSTEM"
)

var (
	walletIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	currencyPattern = regexp.MustCompile(`^[A-Z]{3}$`)

	ErrInsufficientFunds     = errors.New("insufficient funds")
	ErrSystemWalletForbidden = errors.New("system wallets cannot be used in public transfers")
)

// Valid reports whether id has the allowed shape.
func (id WalletID) Valid() bool { return walletIDPattern.MatchString(string(id)) }

// Valid reports whether c is a three-letter upper-case code.
func (c Currency) Valid() bool { return currencyPattern.MatchString(string(c)) }

// Wallet is a balance holder. Balance is in minor units of Currency.
type Wallet struct {
	ID        WalletID
	Kind      WalletKind
	Currency  Currency
	Balance   int64
	UpdatedAt time.Time
}

// IsSystem reports whether w is the funding wallet.
func (w *Wallet) IsSystem() bool { return w.Kind == WalletKindSystem }

// Debit removes a from the wallet. A user wallet may not go below zero;
// the SYSTEM wallet may. On error the balance is unchanged.
func (w *Wallet) Debit(a Amount) error {
	if a <= 0 {
		return ErrInvalidAmount
	}
	if !w.IsSystem() && w.Balance < int64(a) {
		return ErrInsufficientFunds
	}
	next, err := subtractFromBalance(w.Balance, a)
	if err != nil {
		return err
	}
	w.Balance = next
	return nil
}

// Credit adds a to the wallet. On error the balance is unchanged.
func (w *Wallet) Credit(a Amount) error {
	next, err := addToBalance(w.Balance, a)
	if err != nil {
		return err
	}
	w.Balance = next
	return nil
}
