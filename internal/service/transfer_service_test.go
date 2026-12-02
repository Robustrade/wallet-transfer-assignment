package service_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"sync"
	"testing"

	"wallet-transfer-service/internal/db"
	"wallet-transfer-service/internal/domain"
	"wallet-transfer-service/internal/repository"
	"wallet-transfer-service/internal/service"
)

func openTestDB(t *testing.T) *sql.DB {
	t.Helper()
	conn, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func seedWallets(t *testing.T, conn *sql.DB) {
	t.Helper()
	ctx := context.Background()
	if err := repository.CreateWallet(ctx, conn, "w1", 100); err != nil {
		t.Fatalf("seed w1: %v", err)
	}
	if err := repository.CreateWallet(ctx, conn, "w2", 0); err != nil {
		t.Fatalf("seed w2: %v", err)
	}
}

func TestExecuteTransfer_Success(t *testing.T) {
	ctx := context.Background()
	conn := openTestDB(t)
	seedWallets(t, conn)

	tr, created, err := service.ExecuteTransfer(ctx, conn, service.TransferInput{
		IdempotencyKey: "k1", FromWalletID: "w1", ToWalletID: "w2", Amount: 40,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !created {
		t.Error("expected created = true on first call")
	}
	if tr.Status != domain.StatusProcessed {
		t.Errorf("status = %s, want PROCESSED", tr.Status)
	}

	w1, _ := repository.GetWallet(ctx, conn, "w1")
	w2, _ := repository.GetWallet(ctx, conn, "w2")
	if w1.Balance != 60 || w2.Balance != 40 {
		t.Errorf("balances = %d, %d, want 60, 40", w1.Balance, w2.Balance)
	}
}

func TestExecuteTransfer_IdempotentRetrySameParams(t *testing.T) {
	ctx := context.Background()
	conn := openTestDB(t)
	seedWallets(t, conn)

	in := service.TransferInput{IdempotencyKey: "k1", FromWalletID: "w1", ToWalletID: "w2", Amount: 40}

	first, _, err := service.ExecuteTransfer(ctx, conn, in)
	if err != nil {
		t.Fatalf("first call: %v", err)
	}

	second, created, err := service.ExecuteTransfer(ctx, conn, in)
	if err != nil {
		t.Fatalf("second call: %v", err)
	}
	if created {
		t.Error("expected created = false on retry")
	}
	if second.ID != first.ID {
		t.Errorf("retry returned a different transfer: %s vs %s", second.ID, first.ID)
	}

	w1, _ := repository.GetWallet(ctx, conn, "w1")
	if w1.Balance != 60 {
		t.Errorf("retry must not double-debit: balance = %d, want 60", w1.Balance)
	}
}

func TestExecuteTransfer_IdempotencyKeyConflict(t *testing.T) {
	ctx := context.Background()
	conn := openTestDB(t)
	seedWallets(t, conn)

	_, _, err := service.ExecuteTransfer(ctx, conn, service.TransferInput{
		IdempotencyKey: "k1", FromWalletID: "w1", ToWalletID: "w2", Amount: 40,
	})
	if err != nil {
		t.Fatalf("first call: %v", err)
	}

	_, _, err = service.ExecuteTransfer(ctx, conn, service.TransferInput{
		IdempotencyKey: "k1", FromWalletID: "w1", ToWalletID: "w2", Amount: 999,
	})
	if !errors.Is(err, service.ErrIdempotencyConflict) {
		t.Fatalf("err = %v, want ErrIdempotencyConflict", err)
	}
}

func TestExecuteTransfer_InsufficientFunds(t *testing.T) {
	ctx := context.Background()
	conn := openTestDB(t)
	seedWallets(t, conn)

	tr, _, err := service.ExecuteTransfer(ctx, conn, service.TransferInput{
		IdempotencyKey: "k1", FromWalletID: "w1", ToWalletID: "w2", Amount: 99999,
	})
	if !errors.Is(err, repository.ErrInsufficientFunds) {
		t.Fatalf("err = %v, want ErrInsufficientFunds", err)
	}
	if tr == nil || tr.Status != domain.StatusFailed {
		t.Fatalf("expected a FAILED transfer record, got %+v", tr)
	}

	w1, _ := repository.GetWallet(ctx, conn, "w1")
	if w1.Balance != 100 {
		t.Errorf("balance changed after failed transfer: got %d, want 100", w1.Balance)
	}
}

func TestExecuteTransfer_MissingWallet(t *testing.T) {
	ctx := context.Background()
	conn := openTestDB(t)
	seedWallets(t, conn)

	_, _, err := service.ExecuteTransfer(ctx, conn, service.TransferInput{
		IdempotencyKey: "k1", FromWalletID: "w1", ToWalletID: "ghost", Amount: 10,
	})
	if !errors.Is(err, repository.ErrWalletNotFound) {
		t.Fatalf("err = %v, want ErrWalletNotFound", err)
	}

	w1, _ := repository.GetWallet(ctx, conn, "w1")
	if w1.Balance != 100 {
		t.Errorf("balance changed when destination wallet is missing: got %d, want 100", w1.Balance)
	}
}

func TestExecuteTransfer_InvalidInput(t *testing.T) {
	ctx := context.Background()
	conn := openTestDB(t)
	seedWallets(t, conn)

	cases := []service.TransferInput{
		{IdempotencyKey: "", FromWalletID: "w1", ToWalletID: "w2", Amount: 10},
		{IdempotencyKey: "k", FromWalletID: "w1", ToWalletID: "w1", Amount: 10},
		{IdempotencyKey: "k", FromWalletID: "w1", ToWalletID: "w2", Amount: 0},
		{IdempotencyKey: "k", FromWalletID: "w1", ToWalletID: "w2", Amount: -5},
	}
	for i, in := range cases {
		_, _, err := service.ExecuteTransfer(ctx, conn, in)
		if !errors.Is(err, service.ErrInvalidInput) {
			t.Errorf("case %d: err = %v, want ErrInvalidInput", i, err)
		}
	}
}

func TestExecuteTransfer_LedgerBalances(t *testing.T) {
	ctx := context.Background()
	conn := openTestDB(t)
	seedWallets(t, conn)

	_, _, err := service.ExecuteTransfer(ctx, conn, service.TransferInput{
		IdempotencyKey: "k1", FromWalletID: "w1", ToWalletID: "w2", Amount: 40,
	})
	if err != nil {
		t.Fatalf("transfer: %v", err)
	}

	w1Debit, w1Credit, err := repository.SumLedgerByWallet(ctx, conn, "w1")
	if err != nil {
		t.Fatalf("sum ledger w1: %v", err)
	}
	if w1Debit != 40 || w1Credit != 0 {
		t.Errorf("w1 ledger = debit %d credit %d, want 40, 0", w1Debit, w1Credit)
	}

	w2Debit, w2Credit, err := repository.SumLedgerByWallet(ctx, conn, "w2")
	if err != nil {
		t.Fatalf("sum ledger w2: %v", err)
	}
	if w2Debit != 0 || w2Credit != 40 {
		t.Errorf("w2 ledger = debit %d credit %d, want 0, 40", w2Debit, w2Credit)
	}

	// global ledger must always balance: total debits == total credits
	totalDebit := w1Debit + w2Debit
	totalCredit := w1Credit + w2Credit
	if totalDebit != totalCredit {
		t.Errorf("ledger does not balance: debit %d != credit %d", totalDebit, totalCredit)
	}
}

// TestLedgerEntries_EveryTransferHasTwoBalancedEntries checks the
// contract that every transfer - PROCESSED or FAILED - has exactly two
// balanced entries. A FAILED transfer's entries are zero-amount, so the
// ledger still reconciles with wallet balances.
func TestLedgerEntries_EveryTransferHasTwoBalancedEntries(t *testing.T) {
	ctx := context.Background()
	conn := openTestDB(t)
	seedWallets(t, conn)
	if err := repository.CreateWallet(ctx, conn, "big1", math.MaxInt64-5); err != nil {
		t.Fatalf("seed big1: %v", err)
	}
	if err := repository.CreateWallet(ctx, conn, "big2", math.MaxInt64-5); err != nil {
		t.Fatalf("seed big2: %v", err)
	}

	cases := []struct {
		name       string
		in         service.TransferInput
		wantStatus domain.TransferStatus
		wantAmount int64
	}{
		{"processed", service.TransferInput{IdempotencyKey: "ok", FromWalletID: "w1", ToWalletID: "w2", Amount: 40}, domain.StatusProcessed, 40},
		{"insufficient funds", service.TransferInput{IdempotencyKey: "nsf", FromWalletID: "w1", ToWalletID: "w2", Amount: 99999}, domain.StatusFailed, 0},
		{"overflow", service.TransferInput{IdempotencyKey: "ovf", FromWalletID: "big1", ToWalletID: "big2", Amount: 10}, domain.StatusFailed, 0},
	}
	for _, c := range cases {
		tr, _, _ := service.ExecuteTransfer(ctx, conn, c.in)
		if tr == nil || tr.Status != c.wantStatus {
			t.Fatalf("%s: got %+v, want status %s", c.name, tr, c.wantStatus)
		}
		count, err := repository.CountLedgerEntriesByTransfer(ctx, conn, tr.ID)
		if err != nil {
			t.Fatalf("%s: count entries: %v", c.name, err)
		}
		if count != 2 {
			t.Errorf("%s: %d ledger entries, want 2", c.name, count)
		}
		var debit, credit int64
		err = conn.QueryRowContext(ctx, `SELECT
			COALESCE(SUM(CASE WHEN type='DEBIT' THEN amount END),0),
			COALESCE(SUM(CASE WHEN type='CREDIT' THEN amount END),0)
			FROM ledger_entries WHERE transfer_id = ?`, tr.ID).Scan(&debit, &credit)
		if err != nil {
			t.Fatalf("%s: sum entries: %v", c.name, err)
		}
		if debit != c.wantAmount || credit != c.wantAmount {
			t.Errorf("%s: debit %d credit %d, want both %d", c.name, debit, credit, c.wantAmount)
		}
	}
}

// TestExecuteTransfer_ConcurrentSameKey fires many simultaneous requests
// with the SAME idempotency key and checks exactly one creates the
// transfer, everyone sees the same transfer, and money moves once.
func TestExecuteTransfer_ConcurrentSameKey(t *testing.T) {
	ctx := context.Background()
	conn := openTestDB(t)
	seedWallets(t, conn)

	const callers = 20
	in := service.TransferInput{IdempotencyKey: "same-key", FromWalletID: "w1", ToWalletID: "w2", Amount: 40}

	var wg sync.WaitGroup
	var mu sync.Mutex
	ids := map[string]bool{}
	statuses := map[domain.TransferStatus]bool{}
	createdCount := 0

	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			tr, created, err := service.ExecuteTransfer(ctx, conn, in)
			if err != nil {
				t.Errorf("unexpected error: %v", err)
				return
			}
			mu.Lock()
			defer mu.Unlock()
			ids[tr.ID] = true
			statuses[tr.Status] = true
			if created {
				createdCount++
			}
		}()
	}
	wg.Wait()

	if createdCount != 1 {
		t.Errorf("created by %d callers, want exactly 1", createdCount)
	}
	if len(ids) != 1 || len(statuses) != 1 || !statuses[domain.StatusProcessed] {
		t.Errorf("callers saw %d transfer ids and statuses %v, want one id and PROCESSED", len(ids), statuses)
	}

	w1, _ := repository.GetWallet(ctx, conn, "w1")
	w2, _ := repository.GetWallet(ctx, conn, "w2")
	if w1.Balance != 60 || w2.Balance != 40 {
		t.Errorf("balances = %d, %d, want 60, 40 (money must move once)", w1.Balance, w2.Balance)
	}
	var entries int
	if err := conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM ledger_entries`).Scan(&entries); err != nil {
		t.Fatalf("count entries: %v", err)
	}
	if entries != 2 {
		t.Errorf("ledger has %d entries, want 2", entries)
	}
}

// TestExecuteTransfer_Concurrency fires many concurrent transfers against
// the same source wallet and checks the balance never goes negative and
// the number of successful transfers exactly accounts for the balance
// drop - proving no double-spend and no lost updates under contention.
func TestExecuteTransfer_Concurrency(t *testing.T) {
	ctx := context.Background()
	conn := openTestDB(t)
	if err := repository.CreateWallet(ctx, conn, "w1", 100); err != nil {
		t.Fatalf("seed w1: %v", err)
	}
	if err := repository.CreateWallet(ctx, conn, "w2", 0); err != nil {
		t.Fatalf("seed w2: %v", err)
	}

	const attempts = 30
	const amount = int64(10)

	var wg sync.WaitGroup
	var mu sync.Mutex
	successes := 0

	for i := 0; i < attempts; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, _, err := service.ExecuteTransfer(ctx, conn, service.TransferInput{
				IdempotencyKey: fmt.Sprintf("concurrent-%d", i),
				FromWalletID:   "w1",
				ToWalletID:     "w2",
				Amount:         amount,
			})
			if err == nil {
				mu.Lock()
				successes++
				mu.Unlock()
			}
		}(i)
	}
	wg.Wait()

	w1, _ := repository.GetWallet(ctx, conn, "w1")
	w2, _ := repository.GetWallet(ctx, conn, "w2")

	if w1.Balance < 0 {
		t.Fatalf("w1 balance went negative: %d", w1.Balance)
	}
	wantW1 := int64(100) - int64(successes)*amount
	if w1.Balance != wantW1 {
		t.Errorf("w1 balance = %d, want %d (successes=%d)", w1.Balance, wantW1, successes)
	}
	if w2.Balance != int64(successes)*amount {
		t.Errorf("w2 balance = %d, want %d", w2.Balance, int64(successes)*amount)
	}
}
