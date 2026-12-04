package service_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"
	database "github.com/vidyadharbusam/wallet-transfer-assignment/db"
	"github.com/vidyadharbusam/wallet-transfer-assignment/internal/domain"
	"github.com/vidyadharbusam/wallet-transfer-assignment/internal/repository"
	"github.com/vidyadharbusam/wallet-transfer-assignment/internal/service"
)

var (
	testOnce      sync.Once
	testPool      *pgxpool.Pool
	testContainer testcontainers.Container
	testSetupErr  error
)

func TestMain(m *testing.M) {
	code := m.Run()
	if testPool != nil {
		testPool.Close()
	}
	if testContainer != nil {
		_ = testcontainers.TerminateContainer(testContainer)
	}
	os.Exit(code)
}

func setupDatabase(t *testing.T) *pgxpool.Pool {
	t.Helper()
	if os.Getenv("CI") == "" {
		testcontainers.SkipIfProviderIsNotHealthy(t)
	}
	testOnce.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		container, err := postgres.Run(ctx, "postgres:16-alpine",
			postgres.WithDatabase("wallet_test"),
			postgres.WithUsername("wallet"),
			postgres.WithPassword("wallet"),
			testcontainers.WithWaitStrategy(
				wait.ForLog("database system is ready to accept connections").
					WithOccurrence(2).
					WithStartupTimeout(60*time.Second),
			),
		)
		if err != nil {
			testSetupErr = err
			return
		}
		testContainer = container
		connectionString, err := container.ConnectionString(ctx, "sslmode=disable")
		if err != nil {
			testSetupErr = err
			return
		}
		testPool, err = pgxpool.New(ctx, connectionString)
		if err != nil {
			testSetupErr = err
			return
		}
		testSetupErr = database.Migrate(ctx, testPool)
	})
	if testSetupErr != nil {
		t.Fatalf("set up PostgreSQL container: %v", testSetupErr)
	}
	if testPool == nil {
		t.Fatal("test database was not initialized")
	}
	_, err := testPool.Exec(context.Background(),
		"TRUNCATE ledger_entries, transfers, idempotency_records, wallets")
	if err != nil {
		t.Fatalf("clean database: %v", err)
	}
	return testPool
}

func newServices(t *testing.T) (*service.TransferService, *service.WalletService, *pgxpool.Pool) {
	t.Helper()
	pool := setupDatabase(t)
	store := repository.NewStore(pool)
	return service.NewTransferService(store), service.NewWalletService(store), pool
}

func seedWallets(t *testing.T, wallets *service.WalletService, values ...domain.Wallet) {
	t.Helper()
	for _, wallet := range values {
		if _, err := wallets.Create(context.Background(), wallet); err != nil {
			t.Fatalf("create wallet %s: %v", wallet.ID, err)
		}
	}
}

func TestTransferProcessesBalancesAndLedger(t *testing.T) {
	transfers, wallets, pool := newServices(t)
	seedWallets(t, wallets,
		domain.Wallet{ID: "source", Balance: 100},
		domain.Wallet{ID: "destination", Balance: 10},
	)

	result, err := transfers.CreateTransfer(context.Background(), service.TransferRequest{
		IdempotencyKey: "success-1",
		FromWalletID:   "source",
		ToWalletID:     "destination",
		Amount:         40,
	})
	if err != nil {
		t.Fatalf("create transfer: %v", err)
	}
	if result.HTTPStatus != http.StatusCreated {
		t.Fatalf("status = %d, want %d", result.HTTPStatus, http.StatusCreated)
	}

	source, _ := wallets.Get(context.Background(), "source")
	destination, _ := wallets.Get(context.Background(), "destination")
	if source.Balance != 60 || destination.Balance != 50 {
		t.Fatalf("balances = %d/%d, want 60/50", source.Balance, destination.Balance)
	}

	var count int
	var debits, credits int64
	err = pool.QueryRow(context.Background(), `
		SELECT count(*),
		       COALESCE(sum(amount) FILTER (WHERE entry_type = 'DEBIT'), 0),
		       COALESCE(sum(amount) FILTER (WHERE entry_type = 'CREDIT'), 0)
		FROM ledger_entries
	`).Scan(&count, &debits, &credits)
	if err != nil {
		t.Fatalf("read ledger: %v", err)
	}
	if count != 2 || debits != 40 || credits != 40 {
		t.Fatalf("ledger count/debit/credit = %d/%d/%d, want 2/40/40", count, debits, credits)
	}
}

func TestIdempotentReplayAndPayloadConflict(t *testing.T) {
	transfers, wallets, pool := newServices(t)
	seedWallets(t, wallets,
		domain.Wallet{ID: "source", Balance: 100},
		domain.Wallet{ID: "destination", Balance: 0},
	)
	request := service.TransferRequest{
		IdempotencyKey: "replay-1",
		FromWalletID:   "source",
		ToWalletID:     "destination",
		Amount:         25,
	}

	first, err := transfers.CreateTransfer(context.Background(), request)
	if err != nil {
		t.Fatalf("first transfer: %v", err)
	}
	replay, err := transfers.CreateTransfer(context.Background(), request)
	if err != nil {
		t.Fatalf("replayed transfer: %v", err)
	}
	if !replay.Replayed || string(first.Body) != string(replay.Body) {
		t.Fatalf("replay did not return original result: first=%s replay=%s", first.Body, replay.Body)
	}

	request.Amount = 20
	conflict, err := transfers.CreateTransfer(context.Background(), request)
	if err != nil {
		t.Fatalf("conflicting transfer: %v", err)
	}
	if conflict.HTTPStatus != http.StatusConflict {
		t.Fatalf("conflict status = %d, want %d", conflict.HTTPStatus, http.StatusConflict)
	}

	var transferCount, ledgerCount int
	_ = pool.QueryRow(context.Background(), "SELECT count(*) FROM transfers").Scan(&transferCount)
	_ = pool.QueryRow(context.Background(), "SELECT count(*) FROM ledger_entries").Scan(&ledgerCount)
	if transferCount != 1 || ledgerCount != 2 {
		t.Fatalf("rows after replay = %d transfers/%d ledger, want 1/2", transferCount, ledgerCount)
	}
}

func TestInsufficientFundsIsDurableAndReplayable(t *testing.T) {
	transfers, wallets, pool := newServices(t)
	seedWallets(t, wallets,
		domain.Wallet{ID: "source", Balance: 10},
		domain.Wallet{ID: "destination", Balance: 0},
	)
	request := service.TransferRequest{
		IdempotencyKey: "failed-1",
		FromWalletID:   "source",
		ToWalletID:     "destination",
		Amount:         11,
	}
	first, err := transfers.CreateTransfer(context.Background(), request)
	if err != nil {
		t.Fatalf("create failed transfer: %v", err)
	}
	replay, err := transfers.CreateTransfer(context.Background(), request)
	if err != nil {
		t.Fatalf("replay failed transfer: %v", err)
	}
	if first.HTTPStatus != http.StatusUnprocessableEntity || !replay.Replayed {
		t.Fatalf("failed statuses = %d replayed=%v", first.HTTPStatus, replay.Replayed)
	}

	var status, failureCode string
	var ledgerCount int
	_ = pool.QueryRow(context.Background(),
		"SELECT status, failure_code FROM transfers").Scan(&status, &failureCode)
	_ = pool.QueryRow(context.Background(),
		"SELECT count(*) FROM ledger_entries").Scan(&ledgerCount)
	if status != "FAILED" || failureCode != "INSUFFICIENT_FUNDS" || ledgerCount != 0 {
		t.Fatalf("failed transfer = %s/%s with %d entries", status, failureCode, ledgerCount)
	}
}

func TestConcurrentDebitsCannotOverspend(t *testing.T) {
	transfers, wallets, pool := newServices(t)
	seedWallets(t, wallets,
		domain.Wallet{ID: "source", Balance: 100},
		domain.Wallet{ID: "destination-a", Balance: 0},
		domain.Wallet{ID: "destination-b", Balance: 0},
	)

	requests := []service.TransferRequest{
		{IdempotencyKey: "concurrent-a", FromWalletID: "source", ToWalletID: "destination-a", Amount: 80},
		{IdempotencyKey: "concurrent-b", FromWalletID: "source", ToWalletID: "destination-b", Amount: 80},
	}
	results := make(chan service.Result, 2)
	errs := make(chan error, 2)
	start := make(chan struct{})
	var waitGroup sync.WaitGroup
	for _, request := range requests {
		waitGroup.Add(1)
		go func(request service.TransferRequest) {
			defer waitGroup.Done()
			<-start
			result, err := transfers.CreateTransfer(context.Background(), request)
			results <- result
			errs <- err
		}(request)
	}
	close(start)
	waitGroup.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent transfer: %v", err)
		}
	}
	var processed, failed int
	for result := range results {
		switch result.HTTPStatus {
		case http.StatusCreated:
			processed++
		case http.StatusUnprocessableEntity:
			failed++
		}
	}
	source, _ := wallets.Get(context.Background(), "source")
	if processed != 1 || failed != 1 || source.Balance != 20 {
		t.Fatalf("processed/failed/balance = %d/%d/%d, want 1/1/20", processed, failed, source.Balance)
	}
	var ledgerCount int
	_ = pool.QueryRow(context.Background(), "SELECT count(*) FROM ledger_entries").Scan(&ledgerCount)
	if ledgerCount != 2 {
		t.Fatalf("ledger count = %d, want 2", ledgerCount)
	}
}

func TestConcurrentDuplicateKeyCreatesOneTransfer(t *testing.T) {
	transfers, wallets, pool := newServices(t)
	seedWallets(t, wallets,
		domain.Wallet{ID: "source", Balance: 100},
		domain.Wallet{ID: "destination", Balance: 0},
	)
	request := service.TransferRequest{
		IdempotencyKey: "duplicate-concurrent",
		FromWalletID:   "source",
		ToWalletID:     "destination",
		Amount:         30,
	}

	results := make(chan service.Result, 2)
	errs := make(chan error, 2)
	start := make(chan struct{})
	for range 2 {
		go func() {
			<-start
			result, err := transfers.CreateTransfer(context.Background(), request)
			results <- result
			errs <- err
		}()
	}
	close(start)
	first, second := <-results, <-results
	if err := errors.Join(<-errs, <-errs); err != nil {
		t.Fatalf("duplicate requests: %v", err)
	}
	if string(first.Body) != string(second.Body) || first.Replayed == second.Replayed {
		t.Fatalf("duplicate results differ or replay flags invalid: %#v %#v", first, second)
	}

	var transferCount int
	_ = pool.QueryRow(context.Background(), "SELECT count(*) FROM transfers").Scan(&transferCount)
	if transferCount != 1 {
		t.Fatalf("transfer count = %d, want 1", transferCount)
	}
}

func TestInvalidAmountDoesNotConsumeKey(t *testing.T) {
	transfers := service.NewTransferService(nil)
	_, err := transfers.CreateTransfer(context.Background(), service.TransferRequest{
		IdempotencyKey: "correctable",
		FromWalletID:   "source",
		ToWalletID:     "destination",
		Amount:         0,
	})
	if !errors.Is(err, service.ErrInvalidRequest) {
		t.Fatalf("error = %v, want invalid request", err)
	}
}

func TestSelfTransferFailsWithoutLedgerEntries(t *testing.T) {
	transfers, wallets, pool := newServices(t)
	seedWallets(t, wallets, domain.Wallet{ID: "wallet", Balance: 100})

	result, err := transfers.CreateTransfer(context.Background(), service.TransferRequest{
		IdempotencyKey: "self-transfer",
		FromWalletID:   "wallet",
		ToWalletID:     "wallet",
		Amount:         10,
	})
	if err != nil {
		t.Fatalf("self transfer: %v", err)
	}
	if result.HTTPStatus != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want %d", result.HTTPStatus, http.StatusUnprocessableEntity)
	}
	var response service.TransferResponse
	if err := json.Unmarshal(result.Body, &response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if response.Status != domain.TransferFailed || response.Error == nil ||
		response.Error.Code != "SAME_WALLET" {
		t.Fatalf("response = %#v, want SAME_WALLET failure", response)
	}
	var ledgerCount int
	_ = pool.QueryRow(context.Background(), "SELECT count(*) FROM ledger_entries").Scan(&ledgerCount)
	if ledgerCount != 0 {
		t.Fatalf("ledger count = %d, want 0", ledgerCount)
	}
}

func TestDatabaseRejectsProcessedTransferWithoutBalancedLedger(t *testing.T) {
	_, wallets, pool := newServices(t)
	seedWallets(t, wallets,
		domain.Wallet{ID: "source", Balance: 100},
		domain.Wallet{ID: "destination", Balance: 0},
	)
	tx, err := pool.Begin(context.Background())
	if err != nil {
		t.Fatalf("begin transaction: %v", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	_, err = tx.Exec(context.Background(), `
		INSERT INTO transfers (
			id, idempotency_key, from_wallet_id, to_wallet_id, amount, status
		) VALUES ('invalid-transfer', 'invalid-ledger', 'source', 'destination', 10, 'PROCESSED')
	`)
	if err != nil {
		t.Fatalf("insert invalid transfer: %v", err)
	}
	if err := tx.Commit(context.Background()); err == nil {
		t.Fatal("commit succeeded, want deferred ledger constraint violation")
	}
}

func TestLedgerEntriesAreAppendOnly(t *testing.T) {
	transfers, wallets, pool := newServices(t)
	seedWallets(t, wallets,
		domain.Wallet{ID: "source", Balance: 100},
		domain.Wallet{ID: "destination", Balance: 0},
	)
	_, err := transfers.CreateTransfer(context.Background(), service.TransferRequest{
		IdempotencyKey: "append-only",
		FromWalletID:   "source",
		ToWalletID:     "destination",
		Amount:         10,
	})
	if err != nil {
		t.Fatalf("create transfer: %v", err)
	}

	if _, err := pool.Exec(context.Background(), `
		UPDATE ledger_entries SET transfer_id = 'another-transfer'
	`); err == nil {
		t.Fatal("ledger update succeeded, want append-only violation")
	}
	if _, err := pool.Exec(context.Background(), "DELETE FROM ledger_entries"); err == nil {
		t.Fatal("ledger delete succeeded, want append-only violation")
	}
}

func TestMigrationsAreTrackedAndIdempotent(t *testing.T) {
	pool := setupDatabase(t)
	if err := database.Migrate(context.Background(), pool); err != nil {
		t.Fatalf("run migrations again: %v", err)
	}

	var count int
	if err := pool.QueryRow(context.Background(),
		"SELECT count(*) FROM schema_migrations",
	).Scan(&count); err != nil {
		t.Fatalf("count migrations: %v", err)
	}
	if count != 1 {
		t.Fatalf("migration count = %d, want 1", count)
	}
}
