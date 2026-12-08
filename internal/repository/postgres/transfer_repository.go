package postgres

import (
	"context"
	"fmt"

	"github.com/Robustrade/wallet-transfer-assignment/internal/domain"
	"github.com/Robustrade/wallet-transfer-assignment/internal/service"
)

var _ service.TransferRepository = (*transferRepository)(nil)

type transferRepository struct {
	db DBTX
}

// Create inserts the transfer and sets its ID and CreatedAt from the database.
func (r *transferRepository) Create(ctx context.Context, t *domain.Transfer) error {
	// A nil interface is stored as NULL, which satisfies the failed_has_reason constraint for non-FAILED rows.
	var failureReason any
	if t.FailureReason != "" {
		failureReason = t.FailureReason
	}
	err := r.db.QueryRow(ctx,
		`INSERT INTO transfers (from_wallet_id, to_wallet_id, amount, transfer_status, failure_reason)
		 VALUES ($1, $2, $3, $4, $5)
		 RETURNING transfer_id, created_at`,
		t.FromWalletID, t.ToWalletID, t.Amount, string(t.Status), failureReason,
	).Scan(&t.ID, &t.CreatedAt)
	if err != nil {
		return fmt.Errorf("insert transfer: %w", err)
	}
	return nil
}
