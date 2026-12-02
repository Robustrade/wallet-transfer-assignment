package repository

import (
	"context"
	"database/sql"
	"errors"

	"wallet-transfer-service/internal/domain"
)

var ErrTransferNotFound = errors.New("transfer not found")

// CreateTransfer inserts a new PENDING transfer. The idempotency_key
// column is UNIQUE, so a duplicate key fails here with a constraint
// error instead of creating a second transfer.
func CreateTransfer(ctx context.Context, q Querier, t domain.Transfer) error {
	_, err := q.ExecContext(ctx,
		`INSERT INTO transfers (id, idempotency_key, request_hash, from_wallet_id, to_wallet_id, amount, status)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		t.ID, t.IdempotencyKey, t.RequestHash, t.FromWalletID, t.ToWalletID, t.Amount, t.Status)
	return err
}

func GetTransferByIdempotencyKey(ctx context.Context, q Querier, key string) (*domain.Transfer, error) {
	row := q.QueryRowContext(ctx,
		`SELECT id, idempotency_key, request_hash, from_wallet_id, to_wallet_id, amount, status, created_at, updated_at
		 FROM transfers WHERE idempotency_key = ?`, key)
	return scanTransfer(row)
}

func GetTransferByID(ctx context.Context, q Querier, id string) (*domain.Transfer, error) {
	row := q.QueryRowContext(ctx,
		`SELECT id, idempotency_key, request_hash, from_wallet_id, to_wallet_id, amount, status, created_at, updated_at
		 FROM transfers WHERE id = ?`, id)
	return scanTransfer(row)
}

func UpdateTransferStatus(ctx context.Context, q Querier, id string, status domain.TransferStatus) error {
	res, err := q.ExecContext(ctx,
		`UPDATE transfers SET status = ?, updated_at = strftime('%Y-%m-%dT%H:%M:%fZ','now') WHERE id = ?`,
		status, id)
	if err != nil {
		return err
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if rows == 0 {
		return ErrTransferNotFound
	}
	return nil
}

func scanTransfer(row *sql.Row) (*domain.Transfer, error) {
	var t domain.Transfer
	err := row.Scan(&t.ID, &t.IdempotencyKey, &t.RequestHash, &t.FromWalletID, &t.ToWalletID,
		&t.Amount, &t.Status, &t.CreatedAt, &t.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrTransferNotFound
	}
	if err != nil {
		return nil, err
	}
	return &t, nil
}
