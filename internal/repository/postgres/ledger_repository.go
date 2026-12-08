package postgres

import (
	"context"
	"fmt"

	"github.com/Robustrade/wallet-transfer-assignment/internal/domain"
	"github.com/Robustrade/wallet-transfer-assignment/internal/service"
)

var _ service.LedgerRepository = (*ledgerRepository)(nil)

type ledgerRepository struct {
	db DBTX
}

// CreateEntries inserts the entries for one transfer. UNIQUE(transfer_id, entry_type)
// in the schema rejects a second DEBIT or CREDIT for the same transfer.
func (r *ledgerRepository) CreateEntries(ctx context.Context, entries []domain.LedgerEntry) error {
	for _, e := range entries {
		if _, err := r.db.Exec(ctx,
			`INSERT INTO ledger_entries (transfer_id, wallet_id, entry_type, amount)
			 VALUES ($1, $2, $3, $4)`,
			e.TransferID, e.WalletID, string(e.Type), e.Amount); err != nil {
			return fmt.Errorf("insert ledger entry: %w", err)
		}
	}
	return nil
}
