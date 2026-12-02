package repository

import (
	"context"
	"database/sql"
	"errors"

	"wallet-transfer-service/internal/domain"
)

var ErrInsufficientFunds = errors.New("insufficient funds")
var ErrWalletNotFound = errors.New("wallet not found")

func CreateWallet(ctx context.Context, q Querier, id string, balance int64) error {
	_, err := q.ExecContext(ctx,
		`INSERT INTO wallets (id, balance) VALUES (?, ?)`, id, balance)
	return err
}

func GetWallet(ctx context.Context, q Querier, id string) (*domain.Wallet, error) {
	row := q.QueryRowContext(ctx,
		`SELECT id, balance, created_at, updated_at FROM wallets WHERE id = ?`, id)

	var w domain.Wallet
	err := row.Scan(&w.ID, &w.Balance, &w.CreatedAt, &w.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrWalletNotFound
	}
	if err != nil {
		return nil, err
	}
	return &w, nil
}

// DebitWallet lowers the balance only if funds are sufficient, in one
// atomic statement. This avoids a separate read-then-write race: the
// WHERE clause rechecks the balance at the moment of the write.
func DebitWallet(ctx context.Context, q Querier, id string, amount int64) error {
	res, err := q.ExecContext(ctx,
		`UPDATE wallets SET balance = balance - ?, updated_at = strftime('%Y-%m-%dT%H:%M:%fZ','now')
		 WHERE id = ? AND balance >= ?`, amount, id, amount)
	if err != nil {
		return err
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if rows == 0 {
		// either wallet does not exist or balance was too low
		if _, lookupErr := GetWallet(ctx, q, id); lookupErr != nil {
			return lookupErr
		}
		return ErrInsufficientFunds
	}
	return nil
}

func CreditWallet(ctx context.Context, q Querier, id string, amount int64) error {
	res, err := q.ExecContext(ctx,
		`UPDATE wallets SET balance = balance + ?, updated_at = strftime('%Y-%m-%dT%H:%M:%fZ','now')
		 WHERE id = ?`, amount, id)
	if err != nil {
		return err
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if rows == 0 {
		return ErrWalletNotFound
	}
	return nil
}
