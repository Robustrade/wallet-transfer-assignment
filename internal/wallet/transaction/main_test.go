package transaction_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"

	"wallet-transfer-app/version1/internal/models"
	"wallet-transfer-app/version1/internal/testdb"
	walletpersistancedb "wallet-transfer-app/version1/internal/wallet-persistance-db"
	"wallet-transfer-app/version1/internal/wallet/transaction"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

var pool *pgxpool.Pool

func TestMain(m *testing.M) {
	p, err := testdb.Open("transfer_service_test")
	if err != nil {
		fmt.Println("open test database:", err)
		os.Exit(1)
	}
	pool = p
	code := m.Run()
	pool.Close()
	os.Exit(code)
}

// newService empties the database and returns a transfer service on it.
func newService(t *testing.T) *transaction.WalletTransfer {
	t.Helper()
	testdb.Reset(t, pool)
	return transaction.NewWalletTransfer(pool)
}

func wallet(t *testing.T, balance uint64) uuid.UUID {
	t.Helper()
	return testdb.NewWallet(t, pool, balance, "INR", "ACTIVE")
}

func walletWith(t *testing.T, balance uint64, currency, status string) uuid.UUID {
	t.Helper()
	return testdb.NewWallet(t, pool, balance, currency, status)
}

func balance(t *testing.T, accountID uuid.UUID) uint64 {
	t.Helper()
	return testdb.Balance(t, pool, accountID)
}

func setBalance(t *testing.T, accountID uuid.UUID, balance uint64) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), `UPDATE accounts SET balance = $2 WHERE account_id = $1`, accountID, balance); err != nil {
		t.Fatalf("set balance: %v", err)
	}
}

func transferReq(source, destination uuid.UUID, amount uint64, key string) *models.TransferRequest {
	return &models.TransferRequest{SourceAccountID: source, DestinationAccountID: destination, Amount: amount, IdempotencyKey: key}
}

// storedTransfer returns the transfer recorded under key, or nil if there is none.
func storedTransfer(t *testing.T, key string) *walletpersistancedb.Transaction {
	t.Helper()
	txn, err := walletpersistancedb.NewStore(pool).Transactions.GetByIdempotencyKey(context.Background(), key)
	if errors.Is(err, walletpersistancedb.ErrNotFound) {
		return nil
	}
	if err != nil {
		t.Fatalf("read transfer %q: %v", key, err)
	}
	return txn
}

func count(t *testing.T, query string, args ...any) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), query, args...).Scan(&n); err != nil {
		t.Fatalf("count: %v", err)
	}
	return n
}

// requireNoMoneyMoved fails unless no ledger entries exist and no transfer
// other than a FAILED one was recorded.
func requireNoMoneyMoved(t *testing.T) {
	t.Helper()
	if n := count(t, `SELECT count(*) FROM ledger_entries`); n != 0 {
		t.Errorf("ledger entries = %d, want 0", n)
	}
	if n := count(t, `SELECT count(*) FROM transactions WHERE status <> 'FAILED'`); n != 0 {
		t.Errorf("non-FAILED transfers recorded = %d, want 0", n)
	}
}

// requireLedgerConsistent checks the double-entry invariants over the whole database:
//   - every transfer that moved money has exactly two entries: a DEBIT of the
//     source and a CREDIT of the destination, both for the transfer's amount and currency;
//   - only transfers that moved money (not PENDING or FAILED) have ledger entries;
//   - total debits equal total credits;
//   - each wallet's balance equals its starting balance plus credits minus debits.
func requireLedgerConsistent(t *testing.T, startBalances map[uuid.UUID]uint64) {
	t.Helper()

	if n := count(t, `
		SELECT count(*) FROM transactions t
		JOIN ledger_transactions lt USING (transaction_id)
		WHERE (SELECT count(*) FROM ledger_entries e WHERE e.ledger_transaction_id = lt.ledger_transaction_id) <> 2
		   OR NOT EXISTS (SELECT 1 FROM ledger_entries e WHERE e.ledger_transaction_id = lt.ledger_transaction_id
		                  AND e.entry_type = 'DEBIT' AND e.account_id = t.source_account_id
		                  AND e.amount = t.amount AND e.currency = t.currency)
		   OR NOT EXISTS (SELECT 1 FROM ledger_entries e WHERE e.ledger_transaction_id = lt.ledger_transaction_id
		                  AND e.entry_type = 'CREDIT' AND e.account_id = t.destination_account_id
		                  AND e.amount = t.amount AND e.currency = t.currency)`); n != 0 {
		t.Errorf("%d transfers do not have exactly one matching DEBIT and one matching CREDIT", n)
	}

	moved := count(t, `SELECT count(*) FROM transactions WHERE status NOT IN ('PENDING', 'FAILED')`)
	if journaled := count(t, `SELECT count(*) FROM ledger_transactions`); journaled != moved {
		t.Errorf("transfers with ledger entries = %d, transfers that moved money = %d; want equal", journaled, moved)
	}

	if n := count(t, `SELECT count(*) FROM (
		SELECT 1 FROM ledger_entries
		HAVING coalesce(sum(amount) FILTER (WHERE entry_type = 'DEBIT'), 0)
		    <> coalesce(sum(amount) FILTER (WHERE entry_type = 'CREDIT'), 0)) x`); n != 0 {
		t.Error("total debits != total credits")
	}

	for id, start := range startBalances {
		var credits, debits uint64
		err := pool.QueryRow(context.Background(), `
			SELECT coalesce(sum(amount) FILTER (WHERE entry_type = 'CREDIT'), 0),
			       coalesce(sum(amount) FILTER (WHERE entry_type = 'DEBIT'), 0)
			FROM ledger_entries WHERE account_id = $1`, id).Scan(&credits, &debits)
		if err != nil {
			t.Fatalf("sum ledger: %v", err)
		}
		if got, want := balance(t, id), start+credits-debits; got != want {
			t.Errorf("wallet %s: balance %d, but start %d + credits %d - debits %d = %d", id, got, start, credits, debits, want)
		}
	}
}
