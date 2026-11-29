package domain

import (
	"errors"
	"time"
)

// Direction is the side of a ledger posting.
type Direction string

const (
	DirectionDebit  Direction = "DEBIT"
	DirectionCredit Direction = "CREDIT"
)

var (
	ErrSameWallet       = errors.New("source and destination wallets must differ")
	ErrCurrencyMismatch = errors.New("wallet currencies do not match")
	ErrWalletMismatch   = errors.New("wallets do not belong to this transfer")
)

// LedgerEntry is one immutable leg of a transfer.
type LedgerEntry struct {
	ID           int64
	TransferID   string
	WalletID     WalletID
	Direction    Direction
	Amount       Amount
	Currency     Currency
	BalanceAfter int64
	CreatedAt    time.Time
}

// BalanceChange is a wallet whose in-memory Balance already includes Delta.
// Persistence applies Delta and checks it lands on Balance.
type BalanceChange struct {
	Wallet *Wallet
	Delta  int64
}

// CheckParties validates the two wallets before a transfer row exists.
// asserted is the currency the client expects, or "" if it sent none.
// It returns ErrSameWallet or ErrCurrencyMismatch.
func CheckParties(from, to *Wallet, asserted Currency) error {
	if from.ID == to.ID {
		return ErrSameWallet
	}
	if from.Currency != to.Currency {
		return ErrCurrencyMismatch
	}
	if asserted != "" && asserted != from.Currency {
		return ErrCurrencyMismatch
	}
	return nil
}

// Post applies a PENDING transfer to its two locked wallets.
//
//   - On success the balances move, t becomes PROCESSED, and the debit and
//     credit legs are returned with their balance_after values.
//   - If the source cannot cover the amount, t becomes FAILED with
//     insufficient_funds, no balance changes, no entries are returned and
//     the error is ErrInsufficientFunds.
//   - Any other error leaves t and both wallets unchanged.
//
// Both new balances are computed before either wallet is touched, so a
// credit overflow cannot leave the debit applied.
func Post(t *Transfer, from, to *Wallet) ([]LedgerEntry, error) {
	if t.FromWalletID != from.ID || t.ToWalletID != to.ID {
		return nil, ErrWalletMismatch
	}
	if err := CheckParties(from, to, t.Currency); err != nil {
		return nil, err
	}
	if t.Status != StatusPending {
		return nil, ErrInvalidTransition
	}

	src, dst := *from, *to
	if err := src.Debit(t.Amount); err != nil {
		if errors.Is(err, ErrInsufficientFunds) {
			if markErr := t.MarkFailed(FailureInsufficientFunds); markErr != nil {
				return nil, markErr
			}
		}
		return nil, err
	}
	if err := dst.Credit(t.Amount); err != nil {
		return nil, err
	}
	if err := t.MarkProcessed(); err != nil {
		return nil, err
	}

	from.Balance, to.Balance = src.Balance, dst.Balance
	return []LedgerEntry{
		{TransferID: t.ID, WalletID: from.ID, Direction: DirectionDebit, Amount: t.Amount, Currency: t.Currency, BalanceAfter: from.Balance},
		{TransferID: t.ID, WalletID: to.ID, Direction: DirectionCredit, Amount: t.Amount, Currency: t.Currency, BalanceAfter: to.Balance},
	}, nil
}
