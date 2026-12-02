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

// TestLedgerEntries_ScopedToProcessedTransfers pins down who gets
// ledger entries: a PROCESSED transfer always has exactly two
// (balanced), and a FAILED transfer - whether it never touched the
// balance (insufficient funds) or had its debit compensated back
// (overflow on credit) - always has zero, because nothing was
// durably moved for it.
func TestLedgerEntries_ScopedToProcessedTransfers(t *testing.T) {
	ctx := context.Background()
	conn := openTestDB(t)
	seedWallets(t, conn)

	processed, _, err := service.ExecuteTransfer(ctx, conn, service.TransferInput{
		IdempotencyKey: "processed", FromWalletID: "w1", ToWalletID: "w2", Amount: 40,
	})
	if err != nil {
		t.Fatalf("processed transfer: %v", err)
	}
	count, err := repository.CountLedgerEntriesByTransfer(ctx, conn, processed.ID)
	if err != nil {
		t.Fatalf("count ledger entries: %v", err)
	}
	if count != 2 {
		t.Errorf("PROCESSED transfer has %d ledger entries, want 2", count)
	}

	failed, _, err := service.ExecuteTransfer(ctx, conn, service.TransferInput{
		IdempotencyKey: "failed-insufficient", FromWalletID: "w1", ToWalletID: "w2", Amount: 99999,
	})
	if !errors.Is(err, repository.ErrInsufficientFunds) {
		t.Fatalf("err = %v, want ErrInsufficientFunds", err)
	}
	count, err = repository.CountLedgerEntriesByTransfer(ctx, conn, failed.ID)
	if err != nil {
		t.Fatalf("count ledger entries: %v", err)
	}
	if count != 0 {
		t.Errorf("FAILED (insufficient funds) transfer has %d ledger entries, want 0", count)
	}

	if err := repository.CreateWallet(ctx, conn, "big1", math.MaxInt64-5); err != nil {
		t.Fatalf("seed big1: %v", err)
	}
	if err := repository.CreateWallet(ctx, conn, "big2", math.MaxInt64-5); err != nil {
		t.Fatalf("seed big2: %v", err)
	}
	overflowed, _, err := service.ExecuteTransfer(ctx, conn, service.TransferInput{
		IdempotencyKey: "failed-overflow", FromWalletID: "big1", ToWalletID: "big2", Amount: 10,
	})
	if !errors.Is(err, repository.ErrBalanceOverflow) {
		t.Fatalf("err = %v, want ErrBalanceOverflow", err)
	}
	count, err = repository.CountLedgerEntriesByTransfer(ctx, conn, overflowed.ID)
	if err != nil {
		t.Fatalf("count ledger entries: %v", err)
	}
	if count != 0 {
		t.Errorf("FAILED (overflow) transfer has %d ledger entries, want 0", count)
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
