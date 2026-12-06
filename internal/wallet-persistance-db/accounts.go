package walletpersistancedb

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Account is a row of the accounts table. Balance is in minor units (e.g. cents).
type Account struct {
	AccountID  uuid.UUID `json:"account_id"`
	CustomerID uuid.UUID `json:"customer_id"`
	Balance    uint64    `json:"balance"`
	Currency   string    `json:"currency"`
	Status     string    `json:"status"`
	CreatedAt  time.Time `json:"created_at"`
}

// PostgresAccountStore implements AccountStore on Postgres.
type PostgresAccountStore struct {
	db DBTX
}

func NewPostgresAccountStore(db DBTX) *PostgresAccountStore {
	return &PostgresAccountStore{db: db}
}

func scanAccount(row pgx.Row) (Account, error) {
	var a Account
	err := row.Scan(
		&a.AccountID,
		&a.CustomerID,
		&a.Balance,
		&a.Currency,
		&a.Status,
		&a.CreatedAt,
	)
	return a, err
}

// Create inserts acc. AccountID is generated and Status defaults to ACTIVE when empty;
// CreatedAt is filled from the database.
func (s *PostgresAccountStore) Create(ctx context.Context, acc *Account) error {
	if acc.AccountID == uuid.Nil {
		acc.AccountID = uuid.New()
	}
	if acc.Status == "" {
		acc.Status = AccountStatusActive
	}

	const query = `
		INSERT INTO accounts (account_id, customer_id, balance, currency, status)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING created_at
	`
	return s.db.QueryRow(ctx, query,
		acc.AccountID, acc.CustomerID, acc.Balance, acc.Currency, acc.Status,
	).Scan(&acc.CreatedAt)
}

func (s *PostgresAccountStore) GetByID(ctx context.Context, accountID uuid.UUID) (*Account, error) {
	const query = `SELECT ` + accountColumns + ` FROM accounts WHERE account_id = $1`
	return s.getOne(ctx, query, accountID)
}

// LockForTransfer locks both accounts with FOR UPDATE until the transaction ends,
// always in account_id order so that A→B and B→A transfers can't deadlock.
// Run it on a Store built from a pgx.Tx. Returns ErrNotFound if either account is missing.
func (s *PostgresAccountStore) LockForTransfer(ctx context.Context, sourceAccountID, destinationAccountID uuid.UUID) (*Account, *Account, error) {
	const query = `SELECT ` + accountColumns + ` FROM accounts WHERE account_id IN ($1, $2) ORDER BY account_id FOR UPDATE`

	rows, err := s.db.Query(ctx, query, sourceAccountID, destinationAccountID)
	if err != nil {
		return nil, nil, err
	}
	accs, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Account, error) {
		return scanAccount(row)
	})
	if err != nil {
		return nil, nil, err
	}
	if len(accs) != 2 {
		return nil, nil, ErrNotFound
	}
	if accs[0].AccountID != sourceAccountID {
		accs[0], accs[1] = accs[1], accs[0]
	}
	return &accs[0], &accs[1], nil
}

func (s *PostgresAccountStore) getOne(ctx context.Context, query string, args ...any) (*Account, error) {
	a, err := scanAccount(s.db.QueryRow(ctx, query, args...))
	if err != nil {
		return nil, notFound(err)
	}
	return &a, nil
}

func (s *PostgresAccountStore) ListByCustomerID(ctx context.Context, customerID uuid.UUID) ([]Account, error) {
	const query = `SELECT ` + accountColumns + ` FROM accounts WHERE customer_id = $1 ORDER BY created_at`

	rows, err := s.db.Query(ctx, query, customerID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Account, error) {
		return scanAccount(row)
	})
}

func (s *PostgresAccountStore) UpdateBalance(ctx context.Context, accountID uuid.UUID, balance uint64) error {
	const query = `UPDATE accounts SET balance = $2 WHERE account_id = $1`
	return s.execOne(ctx, query, accountID, balance)
}

func (s *PostgresAccountStore) UpdateStatus(ctx context.Context, accountID uuid.UUID, status string) error {
	const query = `UPDATE accounts SET status = $2 WHERE account_id = $1`
	return s.execOne(ctx, query, accountID, status)
}

// execOne runs an UPDATE that must hit exactly one row.
func (s *PostgresAccountStore) execOne(ctx context.Context, query string, args ...any) error {
	tag, err := s.db.Exec(ctx, query, args...)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
