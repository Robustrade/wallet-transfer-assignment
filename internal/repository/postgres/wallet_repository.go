package postgres

import (
	"context"
	"fmt"

	"github.com/Robustrade/wallet-transfer-assignment/internal/domain"
	"github.com/Robustrade/wallet-transfer-assignment/internal/service"
)

var _ service.WalletRepository = (*walletRepository)(nil)

type walletRepository struct {
	db DBTX
}

// LockByIDs locks the wallets with FOR UPDATE. ORDER BY wallet_id ensures every
// transaction locks in the same order, which prevents deadlocks (DESIGN.md §8).
func (r *walletRepository) LockByIDs(ctx context.Context, ids []string) ([]domain.Wallet, error) {
	rows, err := r.db.Query(ctx,
		`SELECT wallet_id, balance FROM wallets
		 WHERE wallet_id = ANY($1)
		 ORDER BY wallet_id
		 FOR UPDATE`, ids)
	if err != nil {
		return nil, fmt.Errorf("lock wallets: %w", err)
	}
	defer rows.Close()

	var wallets []domain.Wallet
	for rows.Next() {
		var w domain.Wallet
		if err := rows.Scan(&w.ID, &w.Balance); err != nil {
			return nil, fmt.Errorf("scan wallet: %w", err)
		}
		wallets = append(wallets, w)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read wallets: %w", err)
	}
	return wallets, nil
}

// SetBalance overwrites the stored balance. The CHECK (balance >= 0) constraint is the backstop.
func (r *walletRepository) SetBalance(ctx context.Context, walletID string, balance int64) error {
	tag, err := r.db.Exec(ctx,
		`UPDATE wallets SET balance = $2 WHERE wallet_id = $1`, walletID, balance)
	if err != nil {
		return fmt.Errorf("set balance: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrWalletNotFound
	}
	return nil
}
