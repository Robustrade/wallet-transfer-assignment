package domain

import (
	"errors"
	"testing"
)

func TestLedgerEntryValidation(t *testing.T) {
	tests := []struct {
		name    string
		entry   LedgerEntry
		wantErr error
	}{
		{
			name: "valid debit",
			entry: LedgerEntry{
				TransferID: "transfer-1",
				WalletID:   "wallet-a",
				Type:       LedgerEntryTypeDebit,
				Amount:     10,
			},
		},
		{
			name: "invalid entry type",
			entry: LedgerEntry{
				TransferID: "transfer-1",
				WalletID:   "wallet-a",
				Type:       "REFUND",
				Amount:     10,
			},
			wantErr: ErrInvalidLedgerEntry,
		},
		{
			name: "non-positive amount",
			entry: LedgerEntry{
				TransferID: "transfer-1",
				WalletID:   "wallet-a",
				Type:       LedgerEntryTypeCredit,
			},
			wantErr: ErrInvalidLedgerEntry,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.entry.Validate()
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("Validate() error = %v, want %v", err, tt.wantErr)
			}
		})
	}
}
