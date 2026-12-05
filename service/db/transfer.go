package db

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"wallet/entity"
)

type TransferRepository interface {
	CreatePending(ctx context.Context, transfer entity.DBTransfer) error
	FindByID(ctx context.Context, id string) (entity.DBTransfer, error)
	MarkProcessed(ctx context.Context, id string) error
	MarkFailed(ctx context.Context, id string, failureCode string) error
}

type Repository struct {
	tx *sql.Tx
}

var _ TransferRepository = (*Repository)(nil)

// New uses the transaction supplied by the shared WithinTx helper.
func New(tx *sql.Tx) *Repository {
	return &Repository{tx: tx}
}

func (r *Repository) CreatePending(ctx context.Context, transfer entity.DBTransfer) error {
	const query = `
		INSERT INTO transfers (id, from_wallet_id, to_wallet_id, amount, status)
		VALUES ($1, $2, $3, $4, $5)`

	_, err := r.tx.ExecContext(ctx, query,
		transfer.Id,
		transfer.FromWalletId,
		transfer.ToWalletId,
		transfer.Amount,
		entity.TransferPending,
	)
	if err != nil {
		return fmt.Errorf("create pending transfer %s: %w", transfer.Id, err)
	}

	return nil
}

func (r *Repository) FindByID(ctx context.Context, id string) (entity.DBTransfer, error) {
	const query = `
		SELECT id, from_wallet_id, to_wallet_id, amount, status,
		       failure_code, created_at, updated_at
		FROM transfers
		WHERE id = $1`

	var transfer entity.DBTransfer
	err := r.tx.QueryRowContext(ctx, query, id).Scan(
		&transfer.Id,
		&transfer.FromWalletId,
		&transfer.ToWalletId,
		&transfer.Amount,
		&transfer.Status,
		&transfer.FailureCode,
		&transfer.CreatedAt,
		&transfer.UpdatedAt,
	)
	if err != nil {
		return entity.DBTransfer{}, fmt.Errorf("find transfer %s: %w", id, err)
	}

	return transfer, nil
}

func (r *Repository) MarkProcessed(ctx context.Context, id string) error {
	return r.updatePending(ctx, id, entity.TransferProcessed, nil)
}

func (r *Repository) MarkFailed(ctx context.Context, id string, failureCode string) error {
	if strings.TrimSpace(failureCode) == "" {
		return fmt.Errorf("mark transfer %s failed: failure code is required", id)
	}

	return r.updatePending(ctx, id, entity.TransferFailed, &failureCode)
}

// updatePending prevents a second transition after a transfer is finalized.
func (r *Repository) updatePending(
	ctx context.Context,
	id string,
	status entity.DBTransferStatus,
	failureCode *string,
) error {
	const query = `
		UPDATE transfers
		SET status = $2, failure_code = $3, updated_at = now()
		WHERE id = $1 AND status = $4`

	result, err := r.tx.ExecContext(ctx, query, id, status, failureCode, entity.TransferPending)
	if err != nil {
		return fmt.Errorf("update transfer %s to %s: %w", id, status, err)
	}

	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("check updated rows for transfer %s: %w", id, err)
	}
	if rows != 1 {
		return fmt.Errorf("transfer %s is missing or already finalized", id)
	}

	return nil
}
