package walletpersistancedb

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Transaction is a row of the transactions table. Amount is in minor units.
type Transaction struct {
	TransactionID        uuid.UUID `json:"transaction_id"`
	SourceAccountID      uuid.UUID `json:"source_account_id"`
	DestinationAccountID uuid.UUID `json:"destination_account_id"`
	Amount               uint64    `json:"amount"`
	Currency             string    `json:"currency"`
	Status               string    `json:"status"`
	CreatedAt            time.Time `json:"created_at"`
	IdempotencyKey       string    `json:"idempotency_key"`
	FailureReason        *string   `json:"failure_reason"` // set only when Status is FAILED
}

// PostgresTransactionStore implements TransactionStore on Postgres.
// It owns all SQL for the transactions table.
type PostgresTransactionStore struct {
	db DBTX
}

func NewPostgresTransactionStore(db DBTX) *PostgresTransactionStore {
	return &PostgresTransactionStore{db: db}
}

func scanTransaction(row pgx.Row) (Transaction, error) {
	var t Transaction
	err := row.Scan(
		&t.TransactionID,
		&t.SourceAccountID,
		&t.DestinationAccountID,
		&t.Amount,
		&t.Currency,
		&t.Status,
		&t.CreatedAt,
		&t.IdempotencyKey,
		&t.FailureReason,
	)
	return t, err
}

// Create inserts txn. TransactionID is generated and Status defaults to PENDING when
// empty; CreatedAt is filled from the database. Returns ErrDuplicateIdempotencyKey
// if a transaction with the same idempotency key already exists.
func (s *PostgresTransactionStore) Create(ctx context.Context, txn *Transaction) error {
	if txn.TransactionID == uuid.Nil {
		txn.TransactionID = uuid.New()
	}
	if txn.Status == "" {
		txn.Status = TransactionStatusPending
	}

	const query = `
		INSERT INTO transactions
			(transaction_id, source_account_id, destination_account_id, amount, currency, status, idempotency_key)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING created_at
	`
	err := s.db.QueryRow(ctx, query,
		txn.TransactionID,
		txn.SourceAccountID,
		txn.DestinationAccountID,
		txn.Amount,
		txn.Currency,
		txn.Status,
		txn.IdempotencyKey,
	).Scan(&txn.CreatedAt)
	if isUniqueViolation(err) {
		return ErrDuplicateIdempotencyKey
	}
	return err
}

func (s *PostgresTransactionStore) GetByID(ctx context.Context, transactionID uuid.UUID) (*Transaction, error) {
	const query = `SELECT ` + transactionColumns + ` FROM transactions WHERE transaction_id = $1`
	return s.getOne(ctx, query, transactionID)
}

func (s *PostgresTransactionStore) GetByIdempotencyKey(ctx context.Context, idempotencyKey string) (*Transaction, error) {
	const query = `SELECT ` + transactionColumns + ` FROM transactions WHERE idempotency_key = $1`
	return s.getOne(ctx, query, idempotencyKey)
}

func (s *PostgresTransactionStore) getOne(ctx context.Context, query string, args ...any) (*Transaction, error) {
	t, err := scanTransaction(s.db.QueryRow(ctx, query, args...))
	if err != nil {
		return nil, notFound(err)
	}
	return &t, nil
}

// MarkFailed moves a PENDING transfer to FAILED and records why. It returns
// ErrNotPending if the transfer has already left PENDING (or does not exist).
func (s *PostgresTransactionStore) MarkFailed(ctx context.Context, transactionID uuid.UUID, reason string) error {
	const query = `UPDATE transactions SET status = 'FAILED', failure_reason = $2 WHERE transaction_id = $1 AND status = 'PENDING'`
	tag, err := s.db.Exec(ctx, query, transactionID, reason)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotPending
	}
	return nil
}

// UpdateStatus moves a PENDING transfer to status. PROCESSED and FAILED are final:
// it returns ErrNotPending if the transfer has already left PENDING (or does not exist).
func (s *PostgresTransactionStore) UpdateStatus(ctx context.Context, transactionID uuid.UUID, status string) error {
	const query = `UPDATE transactions SET status = $2 WHERE transaction_id = $1 AND status = 'PENDING'`
	tag, err := s.db.Exec(ctx, query, transactionID, status)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotPending
	}
	return nil
}
