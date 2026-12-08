package domain_test

import (
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/Robustrade/wallet-transfer-assignment/internal/domain"
)

func TestValidateIdempotencyKey(t *testing.T) {
	tests := []struct {
		name    string
		key     string
		wantErr bool
	}{
		{"accepts a normal key", "abc123", false},
		{"accepts a key at the length limit", strings.Repeat("k", domain.MaxIdempotencyKeyLength), false},
		{"rejects an empty key", "", true},
		{"rejects a key over the length limit", strings.Repeat("k", domain.MaxIdempotencyKeyLength+1), true},
		// The limit counts characters, not bytes: 'é' is 2 bytes in UTF-8.
		{"accepts 100 multibyte characters (200 bytes)", strings.Repeat("é", domain.MaxIdempotencyKeyLength), false},
		{"rejects 101 multibyte characters", strings.Repeat("é", domain.MaxIdempotencyKeyLength+1), true},
		{"accepts 100 four-byte characters", strings.Repeat("😀", domain.MaxIdempotencyKeyLength), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := domain.ValidateIdempotencyKey(tt.key)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if err != nil && !errors.Is(err, domain.ErrInvalidInput) {
				t.Fatalf("err = %v, want it to wrap ErrInvalidInput", err)
			}
		})
	}
}

func TestNewTransfer(t *testing.T) {
	long := strings.Repeat("w", domain.MaxWalletIDLength+1)
	tests := []struct {
		name    string
		from    string
		to      string
		amount  int64
		wantErr bool
	}{
		{"valid", "w1", "w2", 100, false},
		{"empty source", "", "w2", 100, true},
		{"empty destination", "w1", "", 100, true},
		{"source too long", long, "w2", 100, true},
		{"64 multibyte characters (128 bytes) is accepted", strings.Repeat("é", domain.MaxWalletIDLength), "w2", 100, false},
		{"65 multibyte characters is rejected", strings.Repeat("é", domain.MaxWalletIDLength+1), "w2", 100, true},
		{"zero amount", "w1", "w2", 0, true},
		{"negative amount", "w1", "w2", -5, true},
		{"self transfer", "w1", "w1", 100, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tr, err := domain.NewTransfer(tt.from, tt.to, tt.amount)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if err != nil {
				if !errors.Is(err, domain.ErrInvalidInput) {
					t.Fatalf("err = %v, want ErrInvalidInput", err)
				}
				return
			}
			if tr.Status != domain.TransferPending {
				t.Fatalf("status = %s, want PENDING", tr.Status)
			}
		})
	}
}

func TestTransfer_StateMachine(t *testing.T) {
	newPending := func(t *testing.T) *domain.Transfer {
		t.Helper()
		tr, err := domain.NewTransfer("w1", "w2", 100)
		if err != nil {
			t.Fatalf("NewTransfer: %v", err)
		}
		return tr
	}

	t.Run("PENDING to PROCESSED", func(t *testing.T) {
		tr := newPending(t)
		if err := tr.MarkProcessed(); err != nil || tr.Status != domain.TransferProcessed {
			t.Fatalf("MarkProcessed: err=%v status=%s", err, tr.Status)
		}
	})

	t.Run("PENDING to FAILED records the reason", func(t *testing.T) {
		tr := newPending(t)
		if err := tr.MarkFailed(domain.FailureInsufficientFunds); err != nil {
			t.Fatalf("MarkFailed: %v", err)
		}
		if tr.Status != domain.TransferFailed || tr.FailureReason != domain.FailureInsufficientFunds {
			t.Fatalf("status=%s reason=%q", tr.Status, tr.FailureReason)
		}
	})

	t.Run("FAILED cannot become PROCESSED", func(t *testing.T) {
		tr := newPending(t)
		_ = tr.MarkFailed(domain.FailureInsufficientFunds)
		if err := tr.MarkProcessed(); !errors.Is(err, domain.ErrInvalidTransition) {
			t.Fatalf("err = %v, want ErrInvalidTransition", err)
		}
	})

	t.Run("PROCESSED cannot become FAILED", func(t *testing.T) {
		tr := newPending(t)
		_ = tr.MarkProcessed()
		if err := tr.MarkFailed(domain.FailureInsufficientFunds); !errors.Is(err, domain.ErrInvalidTransition) {
			t.Fatalf("err = %v, want ErrInvalidTransition", err)
		}
	})

	t.Run("FAILED requires a reason", func(t *testing.T) {
		tr := newPending(t)
		if err := tr.MarkFailed(""); !errors.Is(err, domain.ErrInvalidInput) {
			t.Fatalf("err = %v, want ErrInvalidInput", err)
		}
	})
}

func TestWallet_DebitAndCredit(t *testing.T) {
	w := &domain.Wallet{ID: "w1", Balance: 50}

	if err := w.Debit(100); !errors.Is(err, domain.ErrInsufficientFunds) {
		t.Fatalf("Debit(100) err = %v, want ErrInsufficientFunds", err)
	}
	if w.Balance != 50 {
		t.Fatalf("balance changed on failed debit: %d", w.Balance)
	}
	if err := w.Debit(50); err != nil || w.Balance != 0 {
		t.Fatalf("Debit(50): err=%v balance=%d, want nil and 0", err, w.Balance)
	}
	if err := w.Credit(25); err != nil || w.Balance != 25 {
		t.Fatalf("Credit(25): err=%v balance=%d, want nil and 25", err, w.Balance)
	}
}

func TestWallet_CreditRejectsOverflow(t *testing.T) {
	w := &domain.Wallet{ID: "w1", Balance: math.MaxInt64}
	err := w.Credit(1)
	if !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("Credit(1) err = %v, want ErrInvalidInput", err)
	}
	if w.Balance != math.MaxInt64 {
		t.Fatalf("balance = %d after rejected credit, want unchanged %d", w.Balance, int64(math.MaxInt64))
	}

	w = &domain.Wallet{ID: "w1", Balance: math.MaxInt64 - 5}
	if err := w.Credit(5); err != nil || w.Balance != math.MaxInt64 {
		t.Fatalf("Credit(5) at limit: err=%v balance=%d, want nil and %d", err, w.Balance, int64(math.MaxInt64))
	}
	if err := w.Credit(1); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("Credit(1) past limit err = %v, want ErrInvalidInput", err)
	}
}

func TestNewTransferEntries_BalancedDebitAndCredit(t *testing.T) {
	tr, err := domain.NewTransfer("w1", "w2", 100)
	if err != nil {
		t.Fatalf("NewTransfer: %v", err)
	}
	if _, err := domain.NewTransferEntries(tr); !errors.Is(err, domain.ErrInvalidTransition) {
		t.Fatalf("pending transfer: err = %v, want ErrInvalidTransition", err)
	}

	_ = tr.MarkProcessed()
	tr.ID = 7
	entries, err := domain.NewTransferEntries(tr)
	if err != nil {
		t.Fatalf("NewTransferEntries: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("got %d entries, want 2", len(entries))
	}
	debit, credit := entries[0], entries[1]
	if debit.Type != domain.EntryDebit || debit.WalletID != "w1" || debit.Amount != 100 {
		t.Fatalf("debit entry = %+v", debit)
	}
	if credit.Type != domain.EntryCredit || credit.WalletID != "w2" || credit.Amount != 100 {
		t.Fatalf("credit entry = %+v", credit)
	}
	if debit.TransferID != 7 || credit.TransferID != 7 {
		t.Fatalf("entries not linked to transfer 7: %+v %+v", debit, credit)
	}
}
