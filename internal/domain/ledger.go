package domain

import "fmt"

// EntryType is the side of a double-entry pair.
type EntryType string

const (
	EntryDebit  EntryType = "DEBIT"
	EntryCredit EntryType = "CREDIT"
)

// LedgerEntry is one side of a double-entry pair. Every PROCESSED transfer has
// exactly one DEBIT (source) and one CREDIT (destination), enforced by UNIQUE(transfer_id, entry_type).
type LedgerEntry struct {
	ID         int64
	TransferID int64
	WalletID   string
	Type       EntryType
	Amount     int64
}

// NewTransferEntries returns the DEBIT and CREDIT entries for a PROCESSED transfer.
// It returns ErrInvalidTransition if the transfer is not PROCESSED.
func NewTransferEntries(t *Transfer) ([]LedgerEntry, error) {
	if t.Status != TransferProcessed {
		return nil, fmt.Errorf("%w: ledger entries require PROCESSED, got %s", ErrInvalidTransition, t.Status)
	}
	return []LedgerEntry{
		{TransferID: t.ID, WalletID: t.FromWalletID, Type: EntryDebit, Amount: t.Amount},
		{TransferID: t.ID, WalletID: t.ToWalletID, Type: EntryCredit, Amount: t.Amount},
	}, nil
}
