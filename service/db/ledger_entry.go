package db

import (
	"context"
	"database/sql"
	"fmt"

	"wallet/entity"
)

type LedgerRepository interface {
	RecordTransfer(
		ctx context.Context,
		transfer entity.DBTransfer,
		senderBalanceAfterPaise int64,
		receiverBalanceAfterPaise int64,
	) error
}

type ledgerRepository struct {
	tx *sql.Tx
}

func NewLedgerRepository(tx *sql.Tx) LedgerRepository {
	return &ledgerRepository{tx: tx}
}

// RecordTransfer writes both postings for a transfer in one SQL statement.
func (r *ledgerRepository) RecordTransfer(
	ctx context.Context,
	transfer entity.DBTransfer,
	senderBalanceAfterPaise int64,
	receiverBalanceAfterPaise int64,
) error {
	const query = `
		INSERT INTO ledger_entries (
			transfer_id,
			wallet_id,
			entry_type,
			amount_paise,
			balance_after_paise
		)
		VALUES
			($1, $2, $3, $4, $5),
			($1, $6, $7, $4, $8)`

	_, err := r.tx.ExecContext(ctx, query,
		transfer.Id,               // $1: shared transfer ID
		transfer.FromWalletId,     // $2: sender
		entity.LedgerEntryDebit,   // $3
		transfer.Amount,           // $4: same positive amount for both entries
		senderBalanceAfterPaise,   // $5
		transfer.ToWalletId,       // $6: receiver
		entity.LedgerEntryCredit,  // $7
		receiverBalanceAfterPaise, // $8
	)
	if err != nil {
		return fmt.Errorf("record ledger entries for transfer %s: %w", transfer.Id, err)
	}

	return nil
}
