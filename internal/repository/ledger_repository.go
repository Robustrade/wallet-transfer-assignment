package repository

import (
	"context"

	"wallet-transfer-service/internal/domain"
)

func InsertLedgerEntry(ctx context.Context, q Querier, e domain.LedgerEntry) error {
	_, err := q.ExecContext(ctx,
		`INSERT INTO ledger_entries (transfer_id, wallet_id, type, amount) VALUES (?, ?, ?, ?)`,
		e.TransferID, e.WalletID, e.Type, e.Amount)
	return err
}

func SumLedgerByWallet(ctx context.Context, q Querier, walletID string) (debit int64, credit int64, err error) {
	row := q.QueryRowContext(ctx,
		`SELECT
			COALESCE(SUM(CASE WHEN type = 'DEBIT' THEN amount ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN type = 'CREDIT' THEN amount ELSE 0 END), 0)
		 FROM ledger_entries WHERE wallet_id = ?`, walletID)
	err = row.Scan(&debit, &credit)
	return
}
