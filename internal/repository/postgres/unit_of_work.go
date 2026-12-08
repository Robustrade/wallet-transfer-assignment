// Package postgres implements the service ports on PostgreSQL. It holds SQL only and
// no business rules.
package postgres

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Robustrade/wallet-transfer-assignment/internal/service"
)

// DBTX is the subset of query methods shared by *pgxpool.Pool and pgx.Tx. Repositories
// take a DBTX, so the same code runs inside or outside a transaction.
type DBTX interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// UnitOfWork runs each service workflow in one transaction.
//
// Isolation is the default READ COMMITTED. Correctness under concurrency comes from
// SELECT ... FOR UPDATE on the wallets, not from the isolation level (DESIGN.md §8).
type UnitOfWork struct {
	pool *pgxpool.Pool
}

// NewUnitOfWork returns a UnitOfWork backed by pool.
func NewUnitOfWork(pool *pgxpool.Pool) *UnitOfWork {
	return &UnitOfWork{pool: pool}
}

// Within begins a transaction, runs fn with repositories bound to it, and commits when fn returns nil.
// Any error, including a unique violation, rolls back. The service relies on this to
// roll back a failed claim before it reads the stored response.
func (u *UnitOfWork) Within(ctx context.Context, fn func(service.Repositories) error) error {
	tx, err := u.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	// Rollback after a successful Commit returns pgx.ErrTxClosed, which is safe to ignore.
	defer func() { _ = tx.Rollback(ctx) }()

	if err := fn(newRepositories(tx)); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit transaction: %w", err)
	}
	return nil
}

func newRepositories(db DBTX) service.Repositories {
	return service.Repositories{
		Wallets:     &walletRepository{db: db},
		Transfers:   &transferRepository{db: db},
		Ledger:      &ledgerRepository{db: db},
		Idempotency: &idempotencyRepository{db: db},
	}
}
