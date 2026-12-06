package walletpersistancedb

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// DBTX is what the stores run their queries on: a *pgxpool.Pool or a pgx.Tx.
// Build a Store on a pgx.Tx to run several store calls in one transaction.
type DBTX interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Store groups every store, all built on the same DBTX.
type Store struct {
	Accounts     AccountStore
	Transactions TransactionStore
	Ledger       LedgerStore
}

func NewStore(db DBTX) *Store {
	return &Store{
		Accounts:     NewPostgresAccountStore(db),
		Transactions: NewPostgresTransactionStore(db),
		Ledger:       NewPostgresLedgerStore(db),
	}
}

// AccountStore persists wallet accounts.
type AccountStore interface {
	Create(ctx context.Context, acc *Account) error
	GetByID(ctx context.Context, accountID uuid.UUID) (*Account, error)
	LockForTransfer(ctx context.Context, sourceAccountID, destinationAccountID uuid.UUID) (source, destination *Account, err error)
	ListByCustomerID(ctx context.Context, customerID uuid.UUID) ([]Account, error)
	UpdateBalance(ctx context.Context, accountID uuid.UUID, balance uint64) error
	UpdateStatus(ctx context.Context, accountID uuid.UUID, status string) error
}

// TransactionStore persists transfer transactions.
type TransactionStore interface {
	Create(ctx context.Context, txn *Transaction) error
	GetByID(ctx context.Context, transactionID uuid.UUID) (*Transaction, error)
	GetByIdempotencyKey(ctx context.Context, idempotencyKey string) (*Transaction, error)
	UpdateStatus(ctx context.Context, transactionID uuid.UUID, status string) error
	MarkFailed(ctx context.Context, transactionID uuid.UUID, reason string) error
}

// LedgerStore persists the double-entry ledger: one LedgerTransaction per
// transfer, with its DEBIT and CREDIT LedgerEntry rows.
type LedgerStore interface {
	CreateLedgerTransaction(ctx context.Context, lt *LedgerTransaction) error
	GetLedgerTransactionByTransactionID(ctx context.Context, transactionID uuid.UUID) (*LedgerTransaction, error)
	CreateEntry(ctx context.Context, entry *LedgerEntry) error
	ListEntriesByLedgerTransactionID(ctx context.Context, ledgerTransactionID uuid.UUID) ([]LedgerEntry, error)
	ListEntriesByAccountID(ctx context.Context, accountID uuid.UUID, limit int) ([]LedgerEntry, error)
}
