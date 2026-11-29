package postgres

import (
	"context"
	"fmt"

	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/domain"
)

// InsertLedgerEntries appends entries in one round trip and fills in their
// IDs and timestamps. The table is append-only; the deferred trigger checks
// at COMMIT that each PROCESSED transfer has exactly its two legs.
func (t *Tx) InsertLedgerEntries(ctx context.Context, entries []domain.LedgerEntry) error {
	n := len(entries)
	transferIDs := make([]string, n)
	walletIDs := make([]string, n)
	directions := make([]string, n)
	amounts := make([]int64, n)
	currencies := make([]string, n)
	balancesAfter := make([]int64, n)
	for i, e := range entries {
		transferIDs[i] = e.TransferID
		walletIDs[i] = string(e.WalletID)
		directions[i] = string(e.Direction)
		amounts[i] = e.Amount.Int64()
		currencies[i] = string(e.Currency)
		balancesAfter[i] = e.BalanceAfter
	}

	rows, err := t.tx.Query(ctx, `
		INSERT INTO ledger_entries (transfer_id, wallet_id, direction, amount, currency, balance_after)
		SELECT * FROM unnest($1::uuid[], $2::text[], $3::text[], $4::bigint[], $5::text[], $6::bigint[])
		RETURNING transfer_id, direction, id, created_at`,
		transferIDs, walletIDs, directions, amounts, currencies, balancesAfter)
	if err != nil {
		return fmt.Errorf("insert ledger entries: %w", err)
	}
	defer rows.Close()

	// RETURNING order is not guaranteed; (transfer_id, direction) is unique.
	type legKey struct {
		transferID string
		direction  domain.Direction
	}
	index := make(map[legKey]int, n)
	for i, e := range entries {
		index[legKey{e.TransferID, e.Direction}] = i
	}
	inserted := 0
	for rows.Next() {
		var k legKey
		var e domain.LedgerEntry
		if err := rows.Scan(&k.transferID, &k.direction, &e.ID, &e.CreatedAt); err != nil {
			return fmt.Errorf("insert ledger entries: %w", err)
		}
		i, ok := index[k]
		if !ok {
			return fmt.Errorf("insert ledger entries: unexpected row %v", k)
		}
		entries[i].ID, entries[i].CreatedAt = e.ID, e.CreatedAt
		inserted++
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("insert ledger entries: %w", err)
	}
	if inserted != n {
		return fmt.Errorf("insert ledger entries: inserted %d of %d", inserted, n)
	}
	return nil
}
