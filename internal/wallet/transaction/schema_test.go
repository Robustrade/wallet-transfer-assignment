package transaction_test

import (
	"context"
	"errors"
	"testing"

	"wallet-transfer-app/version1/internal/wallet/transaction"

	"github.com/google/uuid"
)

// Invariants the database enforces on its own, whatever writes to it.

// Once a transfer has committed, its ledger is history: no entry can be changed,
// deleted or added, and a FAILED transfer cannot be given a ledger afterwards.
func TestLedger_IsAppendOnlyAfterCommit(t *testing.T) {
	svc := newService(t)
	ctx := context.Background()
	a, b := wallet(t, 1000), wallet(t, 500)

	if _, err := svc.InitiateTransfer(ctx, transferReq(a, b, 300, "processed")); err != nil {
		t.Fatalf("transfer: %v", err)
	}
	if _, err := svc.InitiateTransfer(ctx, transferReq(a, b, 5000, "failed")); !errors.Is(err, transaction.ErrInsufficientFunds) {
		t.Fatalf("err = %v, want %v", err, transaction.ErrInsufficientFunds)
	}
	processed, failed := storedTransfer(t, "processed"), storedTransfer(t, "failed")

	var ledgerTxnID uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT ledger_transaction_id FROM ledger_transactions WHERE transaction_id = $1`,
		processed.TransactionID).Scan(&ledgerTxnID); err != nil {
		t.Fatalf("read ledger transaction: %v", err)
	}

	attempts := map[string]struct {
		sql  string
		args []any
	}{
		"change an entry's amount":        {`UPDATE ledger_entries SET amount = amount + 1 WHERE ledger_transaction_id = $1`, []any{ledgerTxnID}},
		"move an entry to another wallet": {`UPDATE ledger_entries SET account_id = $2 WHERE ledger_transaction_id = $1 AND entry_type = 'CREDIT'`, []any{ledgerTxnID, a}},
		"delete an entry":                 {`DELETE FROM ledger_entries WHERE ledger_transaction_id = $1 AND entry_type = 'DEBIT'`, []any{ledgerTxnID}},
		"add a third entry": {`INSERT INTO ledger_entries (ledger_entry_id, ledger_transaction_id, account_id, entry_type, amount, currency)
			VALUES ($1, $2, $3, 'CREDIT', 300, 'INR')`, []any{uuid.New(), ledgerTxnID, b}},
		"change a ledger transaction": {`UPDATE ledger_transactions SET created_at = now() - interval '1 day' WHERE ledger_transaction_id = $1`, []any{ledgerTxnID}},
		"delete a ledger transaction": {`DELETE FROM ledger_transactions WHERE ledger_transaction_id = $1`, []any{ledgerTxnID}},
		"give a FAILED transfer a ledger": {`INSERT INTO ledger_transactions (ledger_transaction_id, transaction_id) VALUES ($1, $2)`,
			[]any{uuid.New(), failed.TransactionID}},
	}
	for name, attempt := range attempts {
		t.Run(name, func(t *testing.T) {
			if _, err := pool.Exec(ctx, attempt.sql, attempt.args...); err == nil {
				t.Error("allowed, want an error")
			}
		})
	}

	if n := count(t, `SELECT count(*) FROM ledger_entries`); n != 2 {
		t.Errorf("ledger entries = %d, want the transfer's 2", n)
	}
	requireLedgerConsistent(t, map[uuid.UUID]uint64{a: 1000, b: 500})
}
