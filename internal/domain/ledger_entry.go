package domain

import (
	"fmt"
	"strings"
)

type LedgerEntryType string

const (
	LedgerEntryTypeDebit  LedgerEntryType = "DEBIT"
	LedgerEntryTypeCredit LedgerEntryType = "CREDIT"
)

type LedgerEntry struct {
	ID         string
	TransferID string
	WalletID   string
	Type       LedgerEntryType
	Amount     int64
}

func (e LedgerEntry) Validate() error {
	if strings.TrimSpace(e.TransferID) == "" || strings.TrimSpace(e.WalletID) == "" {
		return fmt.Errorf("%w: transfer and wallet IDs are required", ErrInvalidLedgerEntry)
	}
	if e.Type != LedgerEntryTypeDebit && e.Type != LedgerEntryTypeCredit {
		return fmt.Errorf("%w: unknown entry type %q", ErrInvalidLedgerEntry, e.Type)
	}
	if e.Amount <= 0 {
		return fmt.Errorf("%w: amount must be greater than zero", ErrInvalidLedgerEntry)
	}
	return nil
}
