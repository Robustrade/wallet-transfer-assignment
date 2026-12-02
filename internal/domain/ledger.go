package domain

type EntryType string

const (
	EntryDebit  EntryType = "DEBIT"
	EntryCredit EntryType = "CREDIT"
)

// LedgerEntry records money that actually moved between wallets. Every
// PROCESSED transfer produces exactly two balanced entries (one DEBIT,
// one CREDIT, same amount). A FAILED transfer produces none: nothing
// in it was ever durably moved, so there is nothing to ledger.
type LedgerEntry struct {
	ID         int64
	TransferID string
	WalletID   string
	Type       EntryType
	Amount     int64
	CreatedAt  string
}
