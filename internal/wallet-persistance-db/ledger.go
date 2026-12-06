package walletpersistancedb

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// LedgerTransaction is a row of the ledger_transactions table: the ledger header
// for one transfer (at most one per transactions row).
type LedgerTransaction struct {
	LedgerTransactionID uuid.UUID `json:"ledger_transaction_id"`
	TransactionID       uuid.UUID `json:"transaction_id"`
	CreatedAt           time.Time `json:"created_at"`
}

// LedgerEntry is a row of the ledger_entries table. A transfer writes two entries
// under one LedgerTransaction: a DEBIT on the source and a CREDIT on the destination.
type LedgerEntry struct {
	LedgerEntryID       uuid.UUID `json:"ledger_entry_id"`
	LedgerTransactionID uuid.UUID `json:"ledger_transaction_id"`
	AccountID           uuid.UUID `json:"account_id"`
	EntryType           string    `json:"entry_type"`
	Amount              uint64    `json:"amount"`
	Currency            string    `json:"currency"`
	CreatedAt           time.Time `json:"created_at"`
}

// PostgresLedgerStore implements LedgerStore on Postgres.
// It owns all SQL for the ledger_transactions and ledger_entries tables.
type PostgresLedgerStore struct {
	db DBTX
}

func NewPostgresLedgerStore(db DBTX) *PostgresLedgerStore {
	return &PostgresLedgerStore{db: db}
}

func scanLedgerEntry(row pgx.Row) (LedgerEntry, error) {
	var e LedgerEntry
	err := row.Scan(
		&e.LedgerEntryID,
		&e.LedgerTransactionID,
		&e.AccountID,
		&e.EntryType,
		&e.Amount,
		&e.Currency,
		&e.CreatedAt,
	)
	return e, err
}

// CreateLedgerTransaction inserts lt. LedgerTransactionID is generated when empty;
// CreatedAt is filled from the database.
func (s *PostgresLedgerStore) CreateLedgerTransaction(ctx context.Context, lt *LedgerTransaction) error {
	if lt.LedgerTransactionID == uuid.Nil {
		lt.LedgerTransactionID = uuid.New()
	}

	const query = `
		INSERT INTO ledger_transactions (ledger_transaction_id, transaction_id)
		VALUES ($1, $2)
		RETURNING created_at
	`
	return s.db.QueryRow(ctx, query, lt.LedgerTransactionID, lt.TransactionID).Scan(&lt.CreatedAt)
}

func (s *PostgresLedgerStore) GetLedgerTransactionByTransactionID(ctx context.Context, transactionID uuid.UUID) (*LedgerTransaction, error) {
	const query = `SELECT ` + ledgerTransactionColumns + ` FROM ledger_transactions WHERE transaction_id = $1`

	var lt LedgerTransaction
	err := s.db.QueryRow(ctx, query, transactionID).Scan(&lt.LedgerTransactionID, &lt.TransactionID, &lt.CreatedAt)
	if err != nil {
		return nil, notFound(err)
	}
	return &lt, nil
}

// CreateEntry inserts entry. LedgerEntryID is generated when empty;
// CreatedAt is filled from the database.
func (s *PostgresLedgerStore) CreateEntry(ctx context.Context, entry *LedgerEntry) error {
	if entry.LedgerEntryID == uuid.Nil {
		entry.LedgerEntryID = uuid.New()
	}

	const query = `
		INSERT INTO ledger_entries
			(ledger_entry_id, ledger_transaction_id, account_id, entry_type, amount, currency)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING created_at
	`
	return s.db.QueryRow(ctx, query,
		entry.LedgerEntryID,
		entry.LedgerTransactionID,
		entry.AccountID,
		entry.EntryType,
		entry.Amount,
		entry.Currency,
	).Scan(&entry.CreatedAt)
}

func (s *PostgresLedgerStore) ListEntriesByLedgerTransactionID(ctx context.Context, ledgerTransactionID uuid.UUID) ([]LedgerEntry, error) {
	const query = `SELECT ` + ledgerEntryColumns + ` FROM ledger_entries WHERE ledger_transaction_id = $1 ORDER BY created_at`
	return s.listEntries(ctx, query, ledgerTransactionID)
}

// ListEntriesByAccountID returns the account's newest entries first, at most limit of them.
func (s *PostgresLedgerStore) ListEntriesByAccountID(ctx context.Context, accountID uuid.UUID, limit int) ([]LedgerEntry, error) {
	const query = `SELECT ` + ledgerEntryColumns + ` FROM ledger_entries WHERE account_id = $1 ORDER BY created_at DESC LIMIT $2`
	return s.listEntries(ctx, query, accountID, limit)
}

func (s *PostgresLedgerStore) listEntries(ctx context.Context, query string, args ...any) ([]LedgerEntry, error) {
	rows, err := s.db.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (LedgerEntry, error) {
		return scanLedgerEntry(row)
	})
}
