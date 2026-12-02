package domain

type EntryType string

const (
	EntryDebit  EntryType = "DEBIT"
	EntryCredit EntryType = "CREDIT"
)

type LedgerEntry struct {
	ID         int64
	TransferID string
	WalletID   string
	Type       EntryType
	Amount     int64
	CreatedAt  string
}
