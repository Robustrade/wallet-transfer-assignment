package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

var ErrWalletNotFound = errors.New("wallet not found")

type WalletRepository interface {
	LockWallets(ctx context.Context, fromID, toID string) error
	GetBalance(ctx context.Context, walletID string) (int64, error)
	SetBalance(ctx context.Context, walletID string, balancePaise int64) error
}

type walletRepository struct {
	tx *sql.Tx
}

func NewWalletRepository(tx *sql.Tx) WalletRepository {
	return &walletRepository{tx: tx}
}

// LockWallets locks both wallets in ID order until the transaction finishes.
// The transfer service validates that the sender and receiver are distinct.
func (r *walletRepository) LockWallets(ctx context.Context, fromID, toID string) error {
	const query = `
		SELECT id
		FROM wallets
		WHERE id IN ($1, $2)
		ORDER BY id
		FOR UPDATE`

	rows, err := r.tx.QueryContext(ctx, query, fromID, toID)
	if err != nil {
		return fmt.Errorf("lock wallets %s and %s: %w", fromID, toID, err)
	}
	defer rows.Close()

	locked := 0
	for rows.Next() {
		locked++
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("read locked wallets: %w", err)
	}
	if locked != 2 {
		return fmt.Errorf("lock wallets %s and %s: %w", fromID, toID, ErrWalletNotFound)
	}

	return nil
}

// GetBalance returns the wallet balance in INR paise.
func (r *walletRepository) GetBalance(ctx context.Context, walletID string) (int64, error) {
	const query = `
		SELECT balance
		FROM wallets
		WHERE id = $1`

	var balance int64
	err := r.tx.QueryRowContext(ctx, query, walletID).Scan(&balance)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("get balance for wallet %s: %w", walletID, ErrWalletNotFound)
	}
	if err != nil {
		return 0, fmt.Errorf("get balance for wallet %s: %w", walletID, err)
	}

	return balance, nil
}

// SetBalance writes the closing balance calculated for a locked wallet.
func (r *walletRepository) SetBalance(
	ctx context.Context,
	walletID string,
	balancePaise int64,
) error {
	const query = `
		UPDATE wallets
		SET balance = $2, updated_at = now()
		WHERE id = $1`

	result, err := r.tx.ExecContext(ctx, query, walletID, balancePaise)
	if err != nil {
		return fmt.Errorf("set balance for wallet %s: %w", walletID, err)
	}

	updated, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("check balance update for wallet %s: %w", walletID, err)
	}
	if updated == 0 {
		return fmt.Errorf("set balance for wallet %s: %w", walletID, ErrWalletNotFound)
	}

	return nil
}
