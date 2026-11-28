package repository

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrIdempotencyRecordNotFound     = errors.New("idempotency record not found")
	ErrIncompleteIdempotencyRecord   = errors.New("idempotency record is incomplete")
	ErrWalletBalanceConflict         = errors.New("wallet balance update affected no row")
	ErrTransferStateConflict         = errors.New("transfer state transition affected no row")
	ErrIdempotencyCompletionConflict = errors.New("idempotency record completion affected no row")
)

type Repository struct {
	pool *pgxpool.Pool
}

type StoredResponse struct {
	StatusCode int
	Body       []byte
}

func New(pool *pgxpool.Pool) *Repository {
	return &Repository{pool: pool}
}

func (r *Repository) Begin(ctx context.Context) (*TransferTx, error) {
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return nil, fmt.Errorf("begin READ COMMITTED transaction: %w", err)
	}
	return &TransferTx{tx: tx}, nil
}
