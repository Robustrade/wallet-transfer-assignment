package integration_test

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shailendra3223/wallet-transfer-assignment/internal/domain"
	"github.com/shailendra3223/wallet-transfer-assignment/internal/handler"
	"github.com/shailendra3223/wallet-transfer-assignment/internal/repository"
	"github.com/shailendra3223/wallet-transfer-assignment/internal/service"
)

func TestPostgresTransferTimeoutRollsBackWalletLockWaitAndAllowsRetry(t *testing.T) {
	ctx, pool, _ := newTransferTest(t)
	seedWallet(t, ctx, pool, "timeout-source", 100)
	seedWallet(t, ctx, pool, "timeout-destination", 0)

	blocker, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin blocking transaction: %v", err)
	}
	defer func() {
		_ = blocker.Rollback(context.Background())
	}()
	var balance int64
	if err := blocker.QueryRow(ctx, `
		SELECT balance FROM wallets WHERE id = 'timeout-source' FOR UPDATE
	`).Scan(&balance); err != nil {
		t.Fatalf("lock source wallet: %v", err)
	}

	request := domain.TransferRequest{
		IdempotencyKey: "timeout-lock-retry",
		FromWalletID:   "timeout-source",
		ToWalletID:     "timeout-destination",
		Amount:         25,
	}
	transferService := service.NewWithTimeout(repository.New(pool), 300*time.Millisecond)
	api := handler.NewTransferHandler(transferService, slog.New(slog.NewTextHandler(io.Discard, nil)))
	startedAt := time.Now()
	response := postTransfer(t, ctx, api, request)
	elapsed := time.Since(startedAt)
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("timed-out transfer status = %d, want 503: %s", response.Code, response.Body)
	}
	if elapsed >= 2*time.Second {
		t.Fatalf("transfer timeout took %s, want less than 2s", elapsed)
	}
	if elapsed < 200*time.Millisecond {
		t.Fatalf("transfer returned after %s, want it to wait for the configured deadline", elapsed)
	}
	assertNoTransferSideEffects(t, ctx, pool, request.IdempotencyKey)
	if got := walletBalance(t, ctx, pool, "timeout-source"); got != 100 {
		t.Errorf("source balance after timeout = %d, want 100", got)
	}
	if got := walletBalance(t, ctx, pool, "timeout-destination"); got != 0 {
		t.Errorf("destination balance after timeout = %d, want 0", got)
	}

	if err := blocker.Rollback(ctx); err != nil {
		t.Fatalf("release blocking transaction: %v", err)
	}
	retry := postTransfer(t, ctx, api, request)
	if retry.Code != http.StatusCreated {
		t.Fatalf("retry status = %d, want 201: %s", retry.Code, retry.Body)
	}
	if got := walletBalance(t, ctx, pool, "timeout-source"); got != 75 {
		t.Errorf("source balance after retry = %d, want 75", got)
	}
	if got := walletBalance(t, ctx, pool, "timeout-destination"); got != 25 {
		t.Errorf("destination balance after retry = %d, want 25", got)
	}
	if got := rowCount(t, ctx, pool, `SELECT count(*) FROM ledger_entries`); got != 2 {
		t.Errorf("ledger entries after retry = %d, want 2", got)
	}
	if got := rowCount(t, ctx, pool, `SELECT count(*) FROM idempotency_records WHERE idempotency_key = $1 AND completed_at IS NOT NULL`, request.IdempotencyKey); got != 1 {
		t.Errorf("completed idempotency records after retry = %d, want 1", got)
	}
	if got := pool.Stat().AcquiredConns(); got != 0 {
		t.Errorf("acquired database connections after retry = %d, want 0", got)
	}
}

func TestPostgresTransferParentCancellationRollsBackAndAllowsRetry(t *testing.T) {
	ctx, pool, _ := newTransferTest(t)
	seedWallet(t, ctx, pool, "cancel-source", 100)
	seedWallet(t, ctx, pool, "cancel-destination", 0)

	blocker, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin blocking transaction: %v", err)
	}
	defer func() {
		_ = blocker.Rollback(context.Background())
	}()
	var balance int64
	if err := blocker.QueryRow(ctx, `
		SELECT balance FROM wallets WHERE id = 'cancel-source' FOR UPDATE
	`).Scan(&balance); err != nil {
		t.Fatalf("lock source wallet: %v", err)
	}

	parentCtx, cancelParent := context.WithCancel(ctx)
	defer cancelParent()
	transferService := service.NewWithTimeout(repository.New(pool), 5*time.Second)
	request := domain.TransferRequest{
		IdempotencyKey: "parent-cancel-retry",
		FromWalletID:   "cancel-source",
		ToWalletID:     "cancel-destination",
		Amount:         25,
	}
	resultCh := make(chan error, 1)
	go func() {
		_, err := transferService.CreateTransfer(parentCtx, request)
		resultCh <- err
	}()
	waitForWalletLockWait(t, ctx, pool)
	cancelStartedAt := time.Now()
	cancelParent()
	select {
	case err := <-resultCh:
		if err == nil {
			t.Fatal("CreateTransfer() error = nil after parent cancellation")
		}
		if time.Since(cancelStartedAt) >= 2*time.Second {
			t.Fatal("parent cancellation did not stop transfer processing promptly")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("CreateTransfer() did not return after parent cancellation")
	}
	assertNoTransferSideEffects(t, ctx, pool, request.IdempotencyKey)
	if got := walletBalance(t, ctx, pool, "cancel-source"); got != 100 {
		t.Errorf("source balance after cancellation = %d, want 100", got)
	}
	if got := walletBalance(t, ctx, pool, "cancel-destination"); got != 0 {
		t.Errorf("destination balance after cancellation = %d, want 0", got)
	}

	if err := blocker.Rollback(ctx); err != nil {
		t.Fatalf("release blocking transaction: %v", err)
	}
	retry, err := service.NewWithTimeout(repository.New(pool), 5*time.Second).CreateTransfer(ctx, request)
	if err != nil {
		t.Fatalf("retry after parent cancellation: %v", err)
	}
	if retry.StatusCode != 201 {
		t.Fatalf("retry status = %d, want 201: %s", retry.StatusCode, retry.Body)
	}
}

func TestPostgresTransferPoolAcquisitionIsBoundedAndReleasesCapacity(t *testing.T) {
	ctx, pool, _ := newTransferTest(t)
	seedWallet(t, ctx, pool, "pool-source", 100)
	seedWallet(t, ctx, pool, "pool-destination", 0)

	poolConfig := pool.Config().Copy()
	poolConfig.MaxConns = 1
	limitedPool, err := pgxpool.NewWithConfig(ctx, poolConfig)
	if err != nil {
		t.Fatalf("create one-connection pool: %v", err)
	}
	t.Cleanup(limitedPool.Close)
	blocker, err := limitedPool.Acquire(ctx)
	if err != nil {
		t.Fatalf("acquire pool connection blocker: %v", err)
	}

	request := domain.TransferRequest{
		IdempotencyKey: "pool-acquire-timeout",
		FromWalletID:   "pool-source",
		ToWalletID:     "pool-destination",
		Amount:         25,
	}
	transferService := service.NewWithTimeout(repository.New(limitedPool), 250*time.Millisecond)
	startedAt := time.Now()
	resultCh := make(chan error, 1)
	go func() {
		_, err := transferService.CreateTransfer(ctx, request)
		resultCh <- err
	}()
	select {
	case err := <-resultCh:
		if err == nil {
			t.Fatal("CreateTransfer() error = nil while pool capacity is exhausted")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("pool acquisition did not respect the transfer timeout")
	}
	if elapsed := time.Since(startedAt); elapsed >= 2*time.Second {
		t.Fatalf("pool acquisition timeout took %s, want less than 2s", elapsed)
	}
	assertNoTransferSideEffects(t, ctx, pool, request.IdempotencyKey)
	if got := walletBalance(t, ctx, pool, "pool-source"); got != 100 {
		t.Errorf("source balance after pool timeout = %d, want 100", got)
	}
	if got := walletBalance(t, ctx, pool, "pool-destination"); got != 0 {
		t.Errorf("destination balance after pool timeout = %d, want 0", got)
	}

	blocker.Release()
	connection, err := limitedPool.Acquire(ctx)
	if err != nil {
		t.Fatalf("acquire connection after timed-out request: %v", err)
	}
	connection.Release()
	if got := limitedPool.Stat().AcquiredConns(); got != 0 {
		t.Errorf("acquired pool connections after release = %d, want 0", got)
	}
}

func waitForWalletLockWait(t *testing.T, ctx context.Context, pool *pgxpool.Pool) {
	t.Helper()
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()

	for {
		var waiting bool
		err := pool.QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1
				FROM pg_stat_activity
				WHERE wait_event_type = 'Lock'
				  AND query ILIKE '%FOR UPDATE%'
			)
		`).Scan(&waiting)
		if err != nil {
			t.Fatalf("check for blocked wallet lock: %v", err)
		}
		if waiting {
			return
		}

		select {
		case <-deadline.C:
			t.Fatal("transfer did not reach the wallet row lock")
		case <-ctx.Done():
			t.Fatalf("test context ended while waiting for lock: %v", ctx.Err())
		case <-ticker.C:
		}
	}
}

func assertNoTransferSideEffects(t *testing.T, ctx context.Context, pool *pgxpool.Pool, key string) {
	t.Helper()
	if got := rowCount(t, ctx, pool, `SELECT count(*) FROM idempotency_records WHERE idempotency_key = $1`, key); got != 0 {
		t.Errorf("idempotency reservations for %q = %d, want 0", key, got)
	}
	if got := rowCount(t, ctx, pool, `SELECT count(*) FROM transfers WHERE idempotency_key = $1`, key); got != 0 {
		t.Errorf("transfers for %q = %d, want 0", key, got)
	}
	if got := rowCount(t, ctx, pool, `SELECT count(*) FROM ledger_entries`); got != 0 {
		t.Errorf("ledger entries = %d, want 0", got)
	}
}
