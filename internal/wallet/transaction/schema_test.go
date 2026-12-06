package transaction_test

import (
	"context"
	"errors"
	"testing"

	"wallet-transfer-app/version1/internal/testdb"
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

// A wallet's status must be one the service knows, and its currency an ISO-4217
// code, whether the wallet is created or changed later.
func TestWallet_StatusAndCurrencyMustBeValid(t *testing.T) {
	testdb.Reset(t, pool)
	ctx := context.Background()

	for _, status := range []string{"ACTIVE", "FROZEN", "CLOSED"} {
		testdb.NewWallet(t, pool, 0, "INR", status) // fails the test if rejected
	}

	invalid := map[string]struct{ status, currency string }{
		"unknown status":          {"SUSPENDED", "INR"},
		"lower-case status":       {"active", "INR"},
		"lower-case currency":     {"ACTIVE", "inr"},
		"currency with a digit":   {"ACTIVE", "IN1"},
		"currency of two letters": {"ACTIVE", "IN"},
	}
	for name, w := range invalid {
		t.Run("create with "+name, func(t *testing.T) {
			// A customer of its own: one customer can have only one wallet per currency.
			customerID := uuid.New()
			if _, err := pool.Exec(ctx, `INSERT INTO customers (customer_id, name) VALUES ($1, 'test customer')`, customerID); err != nil {
				t.Fatalf("create customer: %v", err)
			}
			if _, err := pool.Exec(ctx, `INSERT INTO accounts (account_id, customer_id, currency, status) VALUES ($1, $2, $3, $4)`,
				uuid.New(), customerID, w.currency, w.status); err == nil {
				t.Error("allowed, want an error")
			}
		})
	}

	t.Run("change to an unknown status", func(t *testing.T) {
		id := wallet(t, 0)
		if _, err := pool.Exec(ctx, `UPDATE accounts SET status = 'SUSPENDED' WHERE account_id = $1`, id); err == nil {
			t.Error("allowed, want an error")
		}
	})
}
