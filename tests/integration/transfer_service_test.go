package integration_test

import (
	"bytes"
	"context"
	"encoding/json"
	"math"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shailendra3223/wallet-transfer-assignment/internal/domain"
	"github.com/shailendra3223/wallet-transfer-assignment/internal/repository"
	"github.com/shailendra3223/wallet-transfer-assignment/internal/service"
	"github.com/shailendra3223/wallet-transfer-assignment/migrations"
)

func TestPostgresSuccessfulTransferIsAtomicAndBalanced(t *testing.T) {
	ctx, pool, transferService := newTransferTest(t)
	seedWallet(t, ctx, pool, "source", 1_000)
	seedWallet(t, ctx, pool, "destination", 100)

	response, err := transferService.CreateTransfer(ctx, domain.TransferRequest{
		IdempotencyKey: "successful-transfer",
		FromWalletID:   "source",
		ToWalletID:     "destination",
		Amount:         275,
	})
	if err != nil {
		t.Fatalf("CreateTransfer() error = %v", err)
	}
	if response.StatusCode != 201 {
		t.Fatalf("status code = %d, want 201; body=%s", response.StatusCode, response.Body)
	}

	var result domain.TransferResult
	if err := json.Unmarshal(response.Body, &result); err != nil {
		t.Fatalf("decode transfer result: %v", err)
	}
	if result.Status != domain.TransferStatusProcessed || result.TransferID == "" {
		t.Fatalf("result = %+v, want processed transfer with an ID", result)
	}

	if got := walletBalance(t, ctx, pool, "source"); got != 725 {
		t.Errorf("source balance = %d, want 725", got)
	}
	if got := walletBalance(t, ctx, pool, "destination"); got != 375 {
		t.Errorf("destination balance = %d, want 375", got)
	}
	if got := walletBalance(t, ctx, pool, "source") + walletBalance(t, ctx, pool, "destination"); got != 1_100 {
		t.Errorf("combined wallet balance = %d, want 1100", got)
	}

	var status string
	if err := pool.QueryRow(ctx, `SELECT status FROM transfers WHERE id = $1`, result.TransferID).Scan(&status); err != nil {
		t.Fatalf("read transfer status: %v", err)
	}
	if status != string(domain.TransferStatusProcessed) {
		t.Errorf("stored transfer status = %q, want PROCESSED", status)
	}

	entries := ledgerEntries(t, ctx, pool, result.TransferID)
	if len(entries) != 2 {
		t.Fatalf("ledger entry count = %d, want 2", len(entries))
	}
	assertLedgerEntry(t, entries[0], "source", "DEBIT", 275)
	assertLedgerEntry(t, entries[1], "destination", "CREDIT", 275)

	if got := storedResponseBody(t, ctx, pool, "successful-transfer"); !bytes.Equal(got, response.Body) {
		t.Fatalf("stored response bytes differ from returned response: stored=%q returned=%q", got, response.Body)
	}
}

func TestPostgresIdempotencyReplaysOriginalResponseBeforeValidatingDetails(t *testing.T) {
	ctx, pool, transferService := newTransferTest(t)
	seedWallet(t, ctx, pool, "first-source", 100)
	seedWallet(t, ctx, pool, "first-destination", 0)
	seedWallet(t, ctx, pool, "other-wallet", 50)

	firstRequest := domain.TransferRequest{
		IdempotencyKey: "original-response",
		FromWalletID:   "first-source",
		ToWalletID:     "first-destination",
		Amount:         25,
	}
	first, err := transferService.CreateTransfer(ctx, firstRequest)
	if err != nil {
		t.Fatalf("first CreateTransfer() error = %v", err)
	}

	secondService := service.New(repository.New(pool))
	replay, err := secondService.CreateTransfer(ctx, domain.TransferRequest{
		IdempotencyKey: "original-response",
		FromWalletID:   "other-wallet",
		ToWalletID:     "other-wallet",
		Amount:         -5,
	})
	if err != nil {
		t.Fatalf("duplicate CreateTransfer() error = %v", err)
	}
	if replay.StatusCode != first.StatusCode || !bytes.Equal(replay.Body, first.Body) {
		t.Fatalf("replayed response differs: first=(%d,%q) replay=(%d,%q)",
			first.StatusCode, first.Body, replay.StatusCode, replay.Body)
	}
	if !replay.Replayed {
		t.Error("duplicate response was not marked as replayed")
	}
	if got := rowCount(t, ctx, pool, `SELECT count(*) FROM transfers WHERE idempotency_key = 'original-response'`); got != 1 {
		t.Errorf("transfer count for key = %d, want 1", got)
	}
	if got := rowCount(t, ctx, pool, `SELECT count(*) FROM ledger_entries`); got != 2 {
		t.Errorf("ledger entry count = %d, want 2", got)
	}
	if got := walletBalance(t, ctx, pool, "first-source"); got != 75 {
		t.Errorf("first source balance = %d, want 75", got)
	}
	if got := walletBalance(t, ctx, pool, "first-destination"); got != 25 {
		t.Errorf("first destination balance = %d, want 25", got)
	}
	if got := walletBalance(t, ctx, pool, "other-wallet"); got != 50 {
		t.Errorf("other wallet balance = %d, want 50", got)
	}
}

func TestPostgresTerminalFailuresAreDurableWithoutFinancialSideEffects(t *testing.T) {
	ctx, pool, transferService := newTransferTest(t)
	seedWallet(t, ctx, pool, "poor-wallet", 5)
	seedWallet(t, ctx, pool, "empty-wallet", 0)
	seedWallet(t, ctx, pool, "max-wallet", math.MaxInt64)

	tests := []struct {
		name       string
		request    domain.TransferRequest
		wantCode   string
		wantRecord bool
	}{
		{
			name: "invalid amount",
			request: domain.TransferRequest{
				IdempotencyKey: "invalid-amount",
				FromWalletID:   "poor-wallet",
				ToWalletID:     "empty-wallet",
				Amount:         0,
			},
			wantCode: "INVALID_AMOUNT",
		},
		{
			name: "self transfer",
			request: domain.TransferRequest{
				IdempotencyKey: "self-transfer",
				FromWalletID:   "poor-wallet",
				ToWalletID:     "poor-wallet",
				Amount:         1,
			},
			wantCode: "SAME_WALLET",
		},
		{
			name: "missing source wallet",
			request: domain.TransferRequest{
				IdempotencyKey: "missing-source",
				FromWalletID:   "missing-wallet",
				ToWalletID:     "empty-wallet",
				Amount:         1,
			},
			wantCode: "WALLET_NOT_FOUND",
		},
		{
			name: "missing destination wallet",
			request: domain.TransferRequest{
				IdempotencyKey: "missing-destination",
				FromWalletID:   "poor-wallet",
				ToWalletID:     "missing-wallet",
				Amount:         1,
			},
			wantCode: "WALLET_NOT_FOUND",
		},
		{
			name: "insufficient funds",
			request: domain.TransferRequest{
				IdempotencyKey: "insufficient-funds",
				FromWalletID:   "poor-wallet",
				ToWalletID:     "empty-wallet",
				Amount:         10,
			},
			wantCode:   "INSUFFICIENT_FUNDS",
			wantRecord: true,
		},
		{
			name: "destination overflow",
			request: domain.TransferRequest{
				IdempotencyKey: "destination-overflow",
				FromWalletID:   "poor-wallet",
				ToWalletID:     "max-wallet",
				Amount:         1,
			},
			wantCode:   "DESTINATION_BALANCE_OVERFLOW",
			wantRecord: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			response, err := transferService.CreateTransfer(ctx, tt.request)
			if err != nil {
				t.Fatalf("CreateTransfer() error = %v", err)
			}
			assertBusinessFailure(t, response, tt.wantCode)

			transferCount := rowCount(t, ctx, pool, `SELECT count(*) FROM transfers WHERE idempotency_key = $1`, tt.request.IdempotencyKey)
			if tt.wantRecord && transferCount != 1 {
				t.Errorf("transfer count = %d, want 1", transferCount)
			}
			if !tt.wantRecord && transferCount != 0 {
				t.Errorf("transfer count = %d, want 0", transferCount)
			}
			if tt.wantRecord {
				if got := rowCount(t, ctx, pool, `SELECT count(*) FROM transfers WHERE idempotency_key = $1 AND status = 'FAILED'`, tt.request.IdempotencyKey); got != 1 {
					t.Errorf("failed transfer count = %d, want 1", got)
				}
			}

			if got := rowCount(t, ctx, pool, `SELECT count(*) FROM ledger_entries`); got != 0 {
				t.Errorf("ledger entry count = %d, want 0", got)
			}
		})
	}

	if got := walletBalance(t, ctx, pool, "poor-wallet"); got != 5 {
		t.Errorf("poor wallet balance = %d, want 5", got)
	}
	if got := walletBalance(t, ctx, pool, "empty-wallet"); got != 0 {
		t.Errorf("empty wallet balance = %d, want 0", got)
	}
	if got := walletBalance(t, ctx, pool, "max-wallet"); got != math.MaxInt64 {
		t.Errorf("max wallet balance = %d, want %d", got, int64(math.MaxInt64))
	}

	for _, key := range []string{
		"invalid-amount", "self-transfer", "missing-source",
		"missing-destination", "insufficient-funds", "destination-overflow",
	} {
		if got := rowCount(t, ctx, pool, `SELECT count(*) FROM idempotency_records WHERE idempotency_key = $1 AND completed_at IS NOT NULL`, key); got != 1 {
			t.Errorf("completed idempotency record count for %q = %d, want 1", key, got)
		}
	}
}

func TestPostgresInsufficientFundsFailureReplaysAfterFunding(t *testing.T) {
	ctx, pool, transferService := newTransferTest(t)
	seedWallet(t, ctx, pool, "source", 5)
	seedWallet(t, ctx, pool, "destination", 0)

	first, err := transferService.CreateTransfer(ctx, domain.TransferRequest{
		IdempotencyKey: "funded-later",
		FromWalletID:   "source",
		ToWalletID:     "destination",
		Amount:         10,
	})
	if err != nil {
		t.Fatalf("first CreateTransfer() error = %v", err)
	}
	assertBusinessFailure(t, first, "INSUFFICIENT_FUNDS")

	if _, err := pool.Exec(ctx, `UPDATE wallets SET balance = balance + 20 WHERE id = 'source'`); err != nil {
		t.Fatalf("fund source wallet: %v", err)
	}
	replay, err := service.New(repository.New(pool)).CreateTransfer(ctx, domain.TransferRequest{
		IdempotencyKey: "funded-later",
		FromWalletID:   "source",
		ToWalletID:     "destination",
		Amount:         10,
	})
	if err != nil {
		t.Fatalf("duplicate CreateTransfer() error = %v", err)
	}
	if replay.StatusCode != first.StatusCode || !bytes.Equal(replay.Body, first.Body) {
		t.Fatalf("failure response changed after funding: first=(%d,%q) replay=(%d,%q)",
			first.StatusCode, first.Body, replay.StatusCode, replay.Body)
	}
	if !replay.Replayed {
		t.Error("failure response was not marked as replayed")
	}
	if got := walletBalance(t, ctx, pool, "source"); got != 25 {
		t.Errorf("source balance = %d, want 25 after funding only", got)
	}
	if got := walletBalance(t, ctx, pool, "destination"); got != 0 {
		t.Errorf("destination balance = %d, want 0", got)
	}
	if got := rowCount(t, ctx, pool, `SELECT count(*) FROM ledger_entries`); got != 0 {
		t.Errorf("ledger entry count = %d, want 0", got)
	}
	if got := rowCount(t, ctx, pool, `SELECT count(*) FROM transfers WHERE idempotency_key = 'funded-later' AND status = 'FAILED'`); got != 1 {
		t.Errorf("failed transfer count = %d, want 1", got)
	}
}

func TestPostgresTransferRollsBackOnLedgerFailureAndAllowsRetry(t *testing.T) {
	ctx, pool, transferService := newTransferTest(t)
	seedWallet(t, ctx, pool, "source", 50)
	seedWallet(t, ctx, pool, "destination", 0)

	if _, err := pool.Exec(ctx, `
		CREATE FUNCTION reject_credit_for_test() RETURNS TRIGGER
		LANGUAGE plpgsql AS $$
		BEGIN
			IF NEW.entry_type = 'CREDIT' THEN
				RAISE EXCEPTION 'injected credit ledger failure' USING ERRCODE = 'P0001';
			END IF;
			RETURN NEW;
		END;
		$$
	`); err != nil {
		t.Fatalf("create injected failure function: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		CREATE TRIGGER reject_credit_for_test
		BEFORE INSERT ON ledger_entries
		FOR EACH ROW EXECUTE FUNCTION reject_credit_for_test()
	`); err != nil {
		t.Fatalf("create injected failure trigger: %v", err)
	}

	request := domain.TransferRequest{
		IdempotencyKey: "retry-after-rollback",
		FromWalletID:   "source",
		ToWalletID:     "destination",
		Amount:         20,
	}
	if _, err := transferService.CreateTransfer(ctx, request); err == nil {
		t.Fatal("CreateTransfer() error = nil, want injected ledger failure")
	}
	if got := walletBalance(t, ctx, pool, "source"); got != 50 {
		t.Errorf("source balance after rollback = %d, want 50", got)
	}
	if got := walletBalance(t, ctx, pool, "destination"); got != 0 {
		t.Errorf("destination balance after rollback = %d, want 0", got)
	}
	for _, query := range []string{
		`SELECT count(*) FROM transfers WHERE idempotency_key = 'retry-after-rollback'`,
		`SELECT count(*) FROM ledger_entries`,
		`SELECT count(*) FROM idempotency_records WHERE idempotency_key = 'retry-after-rollback'`,
	} {
		if got := rowCount(t, ctx, pool, query); got != 0 {
			t.Errorf("partial transfer rows after rollback = %d for query %q, want 0", got, query)
		}
	}

	if _, err := pool.Exec(ctx, `DROP TRIGGER reject_credit_for_test ON ledger_entries`); err != nil {
		t.Fatalf("drop injected failure trigger: %v", err)
	}
	if _, err := pool.Exec(ctx, `DROP FUNCTION reject_credit_for_test()`); err != nil {
		t.Fatalf("drop injected failure function: %v", err)
	}

	retry, err := transferService.CreateTransfer(ctx, request)
	if err != nil {
		t.Fatalf("retry CreateTransfer() error = %v", err)
	}
	if retry.StatusCode != 201 {
		t.Fatalf("retry status code = %d, want 201; body=%s", retry.StatusCode, retry.Body)
	}
	if got := walletBalance(t, ctx, pool, "source"); got != 30 {
		t.Errorf("source balance after retry = %d, want 30", got)
	}
	if got := walletBalance(t, ctx, pool, "destination"); got != 20 {
		t.Errorf("destination balance after retry = %d, want 20", got)
	}
}

func TestPostgresConcurrentDebitsCannotDoubleSpend(t *testing.T) {
	ctx, pool, _ := newTransferTest(t)
	seedWallet(t, ctx, pool, "source", 100)
	seedWallet(t, ctx, pool, "destination-a", 0)
	seedWallet(t, ctx, pool, "destination-b", 0)

	requests := []domain.TransferRequest{
		{IdempotencyKey: "competing-a", FromWalletID: "source", ToWalletID: "destination-a", Amount: 80},
		{IdempotencyKey: "competing-b", FromWalletID: "source", ToWalletID: "destination-b", Amount: 80},
	}
	outcomes := concurrentlyCreateTransfers(ctx, pool, requests)

	successes, failures := 0, 0
	for _, outcome := range outcomes {
		if outcome.err != nil {
			t.Fatalf("concurrent CreateTransfer() error = %v", outcome.err)
		}
		switch outcome.response.StatusCode {
		case 201:
			successes++
		case 422:
			failures++
		default:
			t.Fatalf("unexpected status code %d: %s", outcome.response.StatusCode, outcome.response.Body)
		}
	}
	if successes != 1 || failures != 1 {
		t.Fatalf("concurrent outcomes = %d successful, %d failed; want 1 each", successes, failures)
	}
	if got := walletBalance(t, ctx, pool, "source"); got != 20 {
		t.Errorf("source balance = %d, want 20", got)
	}
	destinationTotal := walletBalance(t, ctx, pool, "destination-a") + walletBalance(t, ctx, pool, "destination-b")
	if destinationTotal != 80 {
		t.Errorf("destination total = %d, want 80", destinationTotal)
	}
	if got := walletBalance(t, ctx, pool, "source") + destinationTotal; got != 100 {
		t.Errorf("total wallet balance = %d, want 100", got)
	}
	if got := rowCount(t, ctx, pool, `SELECT count(*) FROM transfers WHERE status = 'PROCESSED'`); got != 1 {
		t.Errorf("processed transfers = %d, want 1", got)
	}
	if got := rowCount(t, ctx, pool, `SELECT count(*) FROM transfers WHERE status = 'FAILED'`); got != 1 {
		t.Errorf("failed transfers = %d, want 1", got)
	}
	if got := rowCount(t, ctx, pool, `SELECT count(*) FROM ledger_entries`); got != 2 {
		t.Errorf("ledger entries = %d, want 2", got)
	}
}

func TestPostgresConcurrentSameKeyDifferentPayloadsReplayOneResult(t *testing.T) {
	ctx, pool, _ := newTransferTest(t)
	for id, balance := range map[string]int64{
		"source-a": 100, "source-b": 100, "destination-a": 0, "destination-b": 0,
	} {
		seedWallet(t, ctx, pool, id, balance)
	}

	requests := []domain.TransferRequest{
		{IdempotencyKey: "concurrent-same-key", FromWalletID: "source-a", ToWalletID: "destination-a", Amount: 10},
		{IdempotencyKey: "concurrent-same-key", FromWalletID: "source-b", ToWalletID: "destination-b", Amount: 20},
	}
	outcomes := concurrentlyCreateTransfers(ctx, pool, requests)
	for _, outcome := range outcomes {
		if outcome.err != nil {
			t.Fatalf("concurrent CreateTransfer() error = %v", outcome.err)
		}
		if outcome.response.StatusCode != 201 {
			t.Fatalf("concurrent status = %d, want 201: %s", outcome.response.StatusCode, outcome.response.Body)
		}
	}
	if !bytes.Equal(outcomes[0].response.Body, outcomes[1].response.Body) {
		t.Fatalf("same-key responses differ: %q and %q", outcomes[0].response.Body, outcomes[1].response.Body)
	}
	if got := rowCount(t, ctx, pool, `SELECT count(*) FROM transfers WHERE idempotency_key = 'concurrent-same-key'`); got != 1 {
		t.Errorf("transfers for shared key = %d, want 1", got)
	}
	if got := rowCount(t, ctx, pool, `SELECT count(*) FROM ledger_entries`); got != 2 {
		t.Errorf("ledger entries = %d, want 2", got)
	}
	if got := walletBalance(t, ctx, pool, "source-a") + walletBalance(t, ctx, pool, "source-b") +
		walletBalance(t, ctx, pool, "destination-a") + walletBalance(t, ctx, pool, "destination-b"); got != 200 {
		t.Errorf("total wallet balance = %d, want 200", got)
	}
}

func TestPostgresOppositeDirectionTransfersUseDeterministicLocks(t *testing.T) {
	ctx, pool, _ := newTransferTest(t)
	seedWallet(t, ctx, pool, "wallet-a", 100)
	seedWallet(t, ctx, pool, "wallet-b", 100)

	requests := []domain.TransferRequest{
		{IdempotencyKey: "a-to-b", FromWalletID: "wallet-a", ToWalletID: "wallet-b", Amount: 10},
		{IdempotencyKey: "b-to-a", FromWalletID: "wallet-b", ToWalletID: "wallet-a", Amount: 20},
	}
	outcomes := concurrentlyCreateTransfers(ctx, pool, requests)
	for _, outcome := range outcomes {
		if outcome.err != nil {
			t.Fatalf("opposite-direction transfer error = %v", outcome.err)
		}
		if outcome.response.StatusCode != 201 {
			t.Fatalf("opposite-direction status = %d, want 201: %s", outcome.response.StatusCode, outcome.response.Body)
		}
	}
	if got := walletBalance(t, ctx, pool, "wallet-a"); got != 110 {
		t.Errorf("wallet-a balance = %d, want 110", got)
	}
	if got := walletBalance(t, ctx, pool, "wallet-b"); got != 90 {
		t.Errorf("wallet-b balance = %d, want 90", got)
	}
	if got := rowCount(t, ctx, pool, `SELECT count(*) FROM ledger_entries`); got != 4 {
		t.Errorf("ledger entries = %d, want 4", got)
	}
}

type concurrentOutcome struct {
	response service.Result
	err      error
}

type ledgerRecord struct {
	walletID  string
	entryType string
	amount    int64
}

func newTransferTest(t *testing.T) (context.Context, *pgxpool.Pool, *service.TransferService) {
	t.Helper()
	ctx, pool := newIsolatedPostgresPool(t)
	if err := migrations.Apply(ctx, pool); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	return ctx, pool, service.New(repository.New(pool))
}

func seedWallet(t *testing.T, ctx context.Context, pool *pgxpool.Pool, id string, balance int64) {
	t.Helper()
	if _, err := pool.Exec(ctx, `INSERT INTO wallets (id, balance) VALUES ($1, $2)`, id, balance); err != nil {
		t.Fatalf("seed wallet %q: %v", id, err)
	}
}

func walletBalance(t *testing.T, ctx context.Context, pool *pgxpool.Pool, id string) int64 {
	t.Helper()
	var balance int64
	if err := pool.QueryRow(ctx, `SELECT balance FROM wallets WHERE id = $1`, id).Scan(&balance); err != nil {
		t.Fatalf("read wallet %q balance: %v", id, err)
	}
	return balance
}

func ledgerEntries(t *testing.T, ctx context.Context, pool *pgxpool.Pool, transferID string) []ledgerRecord {
	t.Helper()
	rows, err := pool.Query(ctx, `
		SELECT wallet_id, entry_type, amount
		FROM ledger_entries
		WHERE transfer_id = $1
		ORDER BY CASE entry_type WHEN 'DEBIT' THEN 0 ELSE 1 END
	`, transferID)
	if err != nil {
		t.Fatalf("read ledger entries: %v", err)
	}
	defer rows.Close()

	var entries []ledgerRecord
	for rows.Next() {
		var entry ledgerRecord
		if err := rows.Scan(&entry.walletID, &entry.entryType, &entry.amount); err != nil {
			t.Fatalf("scan ledger entry: %v", err)
		}
		entries = append(entries, entry)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate ledger entries: %v", err)
	}
	return entries
}

func assertLedgerEntry(t *testing.T, entry ledgerRecord, walletID, entryType string, amount int64) {
	t.Helper()
	if entry.walletID != walletID || entry.entryType != entryType || entry.amount != amount {
		t.Errorf("ledger entry = %+v, want wallet=%s type=%s amount=%d", entry, walletID, entryType, amount)
	}
}

func assertBusinessFailure(t *testing.T, response service.Result, wantCode string) {
	t.Helper()
	if response.StatusCode != 422 {
		t.Fatalf("status code = %d, want 422: %s", response.StatusCode, response.Body)
	}
	var result domain.TransferResult
	if err := json.Unmarshal(response.Body, &result); err != nil {
		t.Fatalf("decode business failure: %v", err)
	}
	if result.Status != domain.TransferStatusFailed || result.Error == nil || result.Error.Code != wantCode {
		t.Fatalf("failure result = %+v, want FAILED with code %s", result, wantCode)
	}
}

func storedResponseBody(t *testing.T, ctx context.Context, pool *pgxpool.Pool, key string) []byte {
	t.Helper()
	var body []byte
	if err := pool.QueryRow(ctx, `SELECT response_body FROM idempotency_records WHERE idempotency_key = $1`, key).Scan(&body); err != nil {
		t.Fatalf("read stored response for key %q: %v", key, err)
	}
	return body
}

func rowCount(t *testing.T, ctx context.Context, pool *pgxpool.Pool, query string, args ...any) int {
	t.Helper()
	var count int
	if err := pool.QueryRow(ctx, query, args...).Scan(&count); err != nil {
		t.Fatalf("query row count: %v", err)
	}
	return count
}

func concurrentlyCreateTransfers(ctx context.Context, pool *pgxpool.Pool, requests []domain.TransferRequest) []concurrentOutcome {
	start := make(chan struct{})
	var ready sync.WaitGroup
	ready.Add(len(requests))
	outcomes := make(chan concurrentOutcome, len(requests))

	for _, request := range requests {
		request := request
		go func() {
			ready.Done()
			<-start
			callCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			result, err := service.New(repository.New(pool)).CreateTransfer(callCtx, request)
			outcomes <- concurrentOutcome{response: result, err: err}
		}()
	}
	ready.Wait()
	close(start)

	results := make([]concurrentOutcome, 0, len(requests))
	for range requests {
		results = append(results, <-outcomes)
	}
	return results
}
