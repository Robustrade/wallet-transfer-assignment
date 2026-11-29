package domain

import (
	"errors"
	"math"
	"testing"
)

func wallets(fromBal, toBal int64) (*Wallet, *Wallet) {
	return &Wallet{ID: "wallet_1", Kind: WalletKindUser, Currency: "USD", Balance: fromBal},
		&Wallet{ID: "wallet_2", Kind: WalletKindUser, Currency: "USD", Balance: toBal}
}

func TestPost_MovesMoneyAndReturnsBalancedLegs(t *testing.T) {
	from, to := wallets(1000, 50)
	tr := NewPendingTransfer("k", from.ID, to.ID, 300, "USD", nil)
	tr.ID = "t-1"

	entries, err := Post(tr, from, to)
	if err != nil {
		t.Fatal(err)
	}
	if from.Balance != 700 || to.Balance != 350 {
		t.Fatalf("balances = %d/%d, want 700/350", from.Balance, to.Balance)
	}
	if tr.Status != StatusProcessed {
		t.Fatalf("status = %s", tr.Status)
	}
	if len(entries) != 2 {
		t.Fatalf("got %d entries, want 2", len(entries))
	}
	debit, credit := entries[0], entries[1]
	if debit.Direction != DirectionDebit || debit.WalletID != from.ID || debit.BalanceAfter != 700 {
		t.Fatalf("bad debit leg: %+v", debit)
	}
	if credit.Direction != DirectionCredit || credit.WalletID != to.ID || credit.BalanceAfter != 350 {
		t.Fatalf("bad credit leg: %+v", credit)
	}
	var sum int64
	for _, e := range entries {
		if e.TransferID != "t-1" || e.Amount != 300 || e.Currency != "USD" {
			t.Fatalf("leg does not match transfer: %+v", e)
		}
		if e.Direction == DirectionCredit {
			sum += e.Amount.Int64()
		} else {
			sum -= e.Amount.Int64()
		}
	}
	if sum != 0 {
		t.Fatalf("legs sum to %d, want 0", sum)
	}
}

func TestPost_ExactBalanceSucceeds(t *testing.T) {
	from, to := wallets(100, 0)
	tr := NewPendingTransfer("k", from.ID, to.ID, 100, "USD", nil)
	if _, err := Post(tr, from, to); err != nil {
		t.Fatal(err)
	}
	if from.Balance != 0 || to.Balance != 100 {
		t.Fatalf("balances = %d/%d", from.Balance, to.Balance)
	}
}

func TestPost_InsufficientFundsFailsTransferAndKeepsBalances(t *testing.T) {
	from, to := wallets(100, 0)
	tr := NewPendingTransfer("k", from.ID, to.ID, 101, "USD", nil)

	entries, err := Post(tr, from, to)
	if !errors.Is(err, ErrInsufficientFunds) {
		t.Fatalf("error = %v, want ErrInsufficientFunds", err)
	}
	if entries != nil {
		t.Fatalf("expected no ledger entries, got %d", len(entries))
	}
	if tr.Status != StatusFailed || tr.FailureReason != FailureInsufficientFunds {
		t.Fatalf("transfer = %s/%q, want FAILED/insufficient_funds", tr.Status, tr.FailureReason)
	}
	if from.Balance != 100 || to.Balance != 0 {
		t.Fatalf("balances changed: %d/%d", from.Balance, to.Balance)
	}
}

func TestPost_CreditOverflowLeavesEverythingUnchanged(t *testing.T) {
	from, to := wallets(10, math.MaxInt64)
	tr := NewPendingTransfer("k", from.ID, to.ID, 1, "USD", nil)

	if _, err := Post(tr, from, to); !errors.Is(err, ErrOverflow) {
		t.Fatalf("error = %v, want ErrOverflow", err)
	}
	if from.Balance != 10 || to.Balance != math.MaxInt64 {
		t.Fatalf("balances changed: %d/%d", from.Balance, to.Balance)
	}
	if tr.Status != StatusPending {
		t.Fatalf("status = %s, want PENDING (not a business outcome)", tr.Status)
	}
}

func TestPost_SystemWalletFundsUserWallet(t *testing.T) {
	sys := &Wallet{ID: "system_usd", Kind: WalletKindSystem, Currency: "USD", Balance: 0}
	user := &Wallet{ID: "wallet_1", Kind: WalletKindUser, Currency: "USD", Balance: 0}
	tr := NewPendingTransfer("seed", sys.ID, user.ID, 1000, "USD", nil)

	if _, err := Post(tr, sys, user); err != nil {
		t.Fatal(err)
	}
	if sys.Balance != -1000 || user.Balance != 1000 {
		t.Fatalf("balances = %d/%d, want -1000/1000", sys.Balance, user.Balance)
	}
	if sys.Balance+user.Balance != 0 {
		t.Fatal("total money must stay zero")
	}
}

func TestPost_RejectsBadInputsWithoutSideEffects(t *testing.T) {
	tests := []struct {
		name    string
		setup   func() (*Transfer, *Wallet, *Wallet)
		wantErr error
	}{
		{"wallets swapped", func() (*Transfer, *Wallet, *Wallet) {
			f, to := wallets(100, 100)
			return NewPendingTransfer("k", f.ID, to.ID, 10, "USD", nil), to, f
		}, ErrWalletMismatch},
		{"currency mismatch", func() (*Transfer, *Wallet, *Wallet) {
			f, to := wallets(100, 100)
			to.Currency = "EUR"
			return NewPendingTransfer("k", f.ID, to.ID, 10, "USD", nil), f, to
		}, ErrCurrencyMismatch},
		{"transfer already processed", func() (*Transfer, *Wallet, *Wallet) {
			f, to := wallets(100, 100)
			tr := NewPendingTransfer("k", f.ID, to.ID, 10, "USD", nil)
			tr.Status = StatusProcessed
			return tr, f, to
		}, ErrInvalidTransition},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tr, from, to := tt.setup()
			startStatus, fb, tb := tr.Status, from.Balance, to.Balance
			if _, err := Post(tr, from, to); !errors.Is(err, tt.wantErr) {
				t.Fatalf("error = %v, want %v", err, tt.wantErr)
			}
			if tr.Status != startStatus || from.Balance != fb || to.Balance != tb {
				t.Fatal("rejected post must not change state")
			}
		})
	}
}

func TestCheckParties(t *testing.T) {
	usd1 := &Wallet{ID: "a", Currency: "USD"}
	usd2 := &Wallet{ID: "b", Currency: "USD"}
	eur := &Wallet{ID: "c", Currency: "EUR"}
	tests := []struct {
		name     string
		from, to *Wallet
		asserted Currency
		wantErr  error
	}{
		{"same currency, nothing asserted", usd1, usd2, "", nil},
		{"asserted currency matches", usd1, usd2, "USD", nil},
		{"asserted currency differs", usd1, usd2, "EUR", ErrCurrencyMismatch},
		{"wallet currencies differ", usd1, eur, "", ErrCurrencyMismatch},
		{"same wallet", usd1, usd1, "", ErrSameWallet},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := CheckParties(tt.from, tt.to, tt.asserted); !errors.Is(err, tt.wantErr) {
				t.Fatalf("error = %v, want %v", err, tt.wantErr)
			}
		})
	}
}
