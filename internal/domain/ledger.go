package domain

type EntryType string

const (
	EntryDebit  EntryType = "DEBIT"
	EntryCredit EntryType = "CREDIT"
)

// LedgerEntry is one side of a transfer's double entry. Every transfer
// produces exactly two balanced entries (one DEBIT, one CREDIT, same
// amount). A PROCESSED transfer carries the real amount; a FAILED one
// carries zero, because no money durably moved.
type LedgerEntry struct {
	ID         int64
	TransferID string
	WalletID   string
	Type       EntryType
	Amount     int64
	CreatedAt  string
}
