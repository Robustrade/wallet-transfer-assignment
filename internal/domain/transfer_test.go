package domain

import (
	"errors"
	"testing"
)

func pending() *Transfer {
	return NewPendingTransfer("key-1", "wallet_1", "wallet_2", 100, "USD", nil)
}

func TestNewPendingTransfer(t *testing.T) {
	tr := pending()
	if tr.Status != StatusPending {
		t.Fatalf("status = %s, want PENDING", tr.Status)
	}
	if tr.Metadata == nil {
		t.Fatal("nil metadata should be normalised to an empty map")
	}
	if tr.FailureReason != "" {
		t.Fatalf("new transfer has failure reason %q", tr.FailureReason)
	}
}

func TestTransfer_LegalTransitions(t *testing.T) {
	t.Run("pending to processed", func(t *testing.T) {
		tr := pending()
		if err := tr.MarkProcessed(); err != nil {
			t.Fatal(err)
		}
		if tr.Status != StatusProcessed || tr.FailureReason != "" {
			t.Fatalf("got %s / %q", tr.Status, tr.FailureReason)
		}
	})
	t.Run("pending to failed", func(t *testing.T) {
		tr := pending()
		if err := tr.MarkFailed(FailureInsufficientFunds); err != nil {
			t.Fatal(err)
		}
		if tr.Status != StatusFailed || tr.FailureReason != FailureInsufficientFunds {
			t.Fatalf("got %s / %q", tr.Status, tr.FailureReason)
		}
	})
}

func TestTransfer_IllegalTransitions(t *testing.T) {
	tests := []struct {
		name  string
		start TransferStatus
		apply func(*Transfer) error
	}{
		{"processed cannot be processed again", StatusProcessed, (*Transfer).MarkProcessed},
		{"processed cannot fail", StatusProcessed, func(t *Transfer) error { return t.MarkFailed(FailureInsufficientFunds) }},
		{"failed cannot be processed", StatusFailed, (*Transfer).MarkProcessed},
		{"failed cannot fail again", StatusFailed, func(t *Transfer) error { return t.MarkFailed(FailureInsufficientFunds) }},
		{"unknown state cannot move", TransferStatus("DONE"), (*Transfer).MarkProcessed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tr := pending()
			tr.Status = tt.start
			err := tt.apply(tr)
			if !errors.Is(err, ErrInvalidTransition) {
				t.Fatalf("error = %v, want ErrInvalidTransition", err)
			}
			if tr.Status != tt.start {
				t.Fatalf("status changed to %s on a rejected transition", tr.Status)
			}
		})
	}
}

func TestTransfer_MarkFailedRequiresReason(t *testing.T) {
	tr := pending()
	if err := tr.MarkFailed(""); err == nil {
		t.Fatal("expected an error for an empty reason")
	}
	if tr.Status != StatusPending {
		t.Fatalf("status = %s, want PENDING", tr.Status)
	}
}
