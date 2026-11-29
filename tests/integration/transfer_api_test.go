package integration_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shailendra3223/wallet-transfer-assignment/internal/domain"
	"github.com/shailendra3223/wallet-transfer-assignment/internal/handler"
	"github.com/shailendra3223/wallet-transfer-assignment/internal/repository"
	"github.com/shailendra3223/wallet-transfer-assignment/internal/service"
	"github.com/shailendra3223/wallet-transfer-assignment/migrations"
)

func TestPostgresTransferAPIProcessesAndBalancesTransfer(t *testing.T) {
	ctx, pool, api := newTransferAPI(t)
	seedWallet(t, ctx, pool, "api-source", 1_000)
	seedWallet(t, ctx, pool, "api-destination", 100)

	request := domain.TransferRequest{
		IdempotencyKey: "api-success",
		FromWalletID:   "api-source",
		ToWalletID:     "api-destination",
		Amount:         275,
	}
	response := postTransfer(t, ctx, api, request)
	assertAPIResponse(t, response, http.StatusCreated)

	var result domain.TransferResult
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatalf("decode transfer response: %v", err)
	}
	if result.TransferID == "" || result.Status != domain.TransferStatusProcessed {
		t.Fatalf("transfer result = %+v, want a processed transfer with an ID", result)
	}
	if got := walletBalance(t, ctx, pool, "api-source"); got != 725 {
		t.Errorf("source balance = %d, want 725", got)
	}
	if got := walletBalance(t, ctx, pool, "api-destination"); got != 375 {
		t.Errorf("destination balance = %d, want 375", got)
	}

	entries := ledgerEntries(t, ctx, pool, result.TransferID)
	if len(entries) != 2 {
		t.Fatalf("ledger entry count = %d, want exactly 2", len(entries))
	}
	assertLedgerEntry(t, entries[0], "api-source", "DEBIT", 275)
	assertLedgerEntry(t, entries[1], "api-destination", "CREDIT", 275)
	if got := storedResponseBody(t, ctx, pool, request.IdempotencyKey); !bytes.Equal(got, response.Body.Bytes()) {
		t.Fatalf("stored response bytes = %q, want exact HTTP body %q", got, response.Body.Bytes())
	}
}

func TestPostgresTransferAPIReplaysOriginalResponseForSameAndChangedPayload(t *testing.T) {
	ctx, pool, api := newTransferAPI(t)
	seedWallet(t, ctx, pool, "api-source", 100)
	seedWallet(t, ctx, pool, "api-destination", 0)
	seedWallet(t, ctx, pool, "other-wallet", 50)

	originalRequest := domain.TransferRequest{
		IdempotencyKey: "api-replay",
		FromWalletID:   "api-source",
		ToWalletID:     "api-destination",
		Amount:         25,
	}
	first := postTransfer(t, ctx, api, originalRequest)
	assertAPIResponse(t, first, http.StatusCreated)

	identicalReplay := postTransfer(t, ctx, api, originalRequest)
	assertSameAPIResponse(t, identicalReplay, first)

	changedReplay := postTransfer(t, ctx, api, domain.TransferRequest{
		IdempotencyKey: "api-replay",
		FromWalletID:   "other-wallet",
		ToWalletID:     "other-wallet",
		Amount:         -5,
	})
	assertSameAPIResponse(t, changedReplay, first)

	nulWalletReplay := postTransfer(t, ctx, api, domain.TransferRequest{
		IdempotencyKey: "api-replay",
		FromWalletID:   "changed\x00wallet",
		ToWalletID:     "another\x00wallet",
		Amount:         999,
	})
	assertSameAPIResponse(t, nulWalletReplay, first)

	if got := rowCount(t, ctx, pool, `SELECT count(*) FROM transfers WHERE idempotency_key = $1`, originalRequest.IdempotencyKey); got != 1 {
		t.Errorf("transfer count for key = %d, want 1", got)
	}
	if got := rowCount(t, ctx, pool, `SELECT count(*) FROM ledger_entries`); got != 2 {
		t.Errorf("ledger entry count = %d, want 2", got)
	}
	if got := walletBalance(t, ctx, pool, "api-source"); got != 75 {
		t.Errorf("source balance = %d, want 75", got)
	}
	if got := walletBalance(t, ctx, pool, "api-destination"); got != 25 {
		t.Errorf("destination balance = %d, want 25", got)
	}
	if got := walletBalance(t, ctx, pool, "other-wallet"); got != 50 {
		t.Errorf("other wallet balance = %d, want 50", got)
	}
}

func TestPostgresTransferAPIConcurrentSameKeyReturnsOneOriginalResult(t *testing.T) {
	ctx, pool, api := newTransferAPI(t)
	seedWallet(t, ctx, pool, "api-source", 100)
	seedWallet(t, ctx, pool, "api-destination", 0)
	seedWallet(t, ctx, pool, "other-source", 100)
	seedWallet(t, ctx, pool, "other-destination", 0)

	requests := []domain.TransferRequest{
		{IdempotencyKey: "api-concurrent-key", FromWalletID: "api-source", ToWalletID: "api-destination", Amount: 10},
		{IdempotencyKey: "api-concurrent-key", FromWalletID: "other-source", ToWalletID: "other-destination", Amount: 20},
	}
	outcomes := concurrentlyPostTransfers(ctx, api, requests)
	for _, outcome := range outcomes {
		if outcome.err != nil {
			t.Fatalf("concurrent HTTP transfer error: %v", outcome.err)
		}
		if outcome.statusCode != http.StatusCreated {
			t.Fatalf("concurrent HTTP status = %d, want 201: %s", outcome.statusCode, outcome.body)
		}
		if outcome.contentType != "application/json" {
			t.Errorf("concurrent Content-Type = %q, want application/json", outcome.contentType)
		}
	}
	if !bytes.Equal(outcomes[0].body, outcomes[1].body) {
		t.Fatalf("concurrent same-key responses differ: %q and %q", outcomes[0].body, outcomes[1].body)
	}
	if got := rowCount(t, ctx, pool, `SELECT count(*) FROM transfers WHERE idempotency_key = 'api-concurrent-key'`); got != 1 {
		t.Errorf("transfers for shared key = %d, want 1", got)
	}
	if got := rowCount(t, ctx, pool, `SELECT count(*) FROM ledger_entries`); got != 2 {
		t.Errorf("ledger entries = %d, want 2", got)
	}
	var fromWalletID, toWalletID string
	var amount int64
	if err := pool.QueryRow(ctx, `
		SELECT from_wallet_id, to_wallet_id, amount
		FROM transfers
		WHERE idempotency_key = 'api-concurrent-key'
	`).Scan(&fromWalletID, &toWalletID, &amount); err != nil {
		t.Fatalf("read winning concurrent transfer: %v", err)
	}
	switch {
	case fromWalletID == "api-source" && toWalletID == "api-destination" && amount == 10:
		if got := walletBalance(t, ctx, pool, "api-source"); got != 90 {
			t.Errorf("winning source balance = %d, want 90", got)
		}
		if got := walletBalance(t, ctx, pool, "api-destination"); got != 10 {
			t.Errorf("winning destination balance = %d, want 10", got)
		}
	case fromWalletID == "other-source" && toWalletID == "other-destination" && amount == 20:
		if got := walletBalance(t, ctx, pool, "other-source"); got != 80 {
			t.Errorf("winning source balance = %d, want 80", got)
		}
		if got := walletBalance(t, ctx, pool, "other-destination"); got != 20 {
			t.Errorf("winning destination balance = %d, want 20", got)
		}
	default:
		t.Fatalf("stored transfer = (%s, %s, %d), not one of the concurrent requests", fromWalletID, toWalletID, amount)
	}
	if got := walletBalance(t, ctx, pool, "api-source") + walletBalance(t, ctx, pool, "api-destination") +
		walletBalance(t, ctx, pool, "other-source") + walletBalance(t, ctx, pool, "other-destination"); got != 200 {
		t.Errorf("total wallet balance = %d, want 200", got)
	}
}

func TestPostgresTransferAPIConcurrentDebitsCannotDoubleSpend(t *testing.T) {
	ctx, pool, api := newTransferAPI(t)
	seedWallet(t, ctx, pool, "api-source", 100)
	seedWallet(t, ctx, pool, "destination-a", 0)
	seedWallet(t, ctx, pool, "destination-b", 0)

	requests := []domain.TransferRequest{
		{IdempotencyKey: "api-competing-a", FromWalletID: "api-source", ToWalletID: "destination-a", Amount: 80},
		{IdempotencyKey: "api-competing-b", FromWalletID: "api-source", ToWalletID: "destination-b", Amount: 80},
	}
	outcomes := concurrentlyPostTransfers(ctx, api, requests)
	successes, failures := 0, 0
	for _, outcome := range outcomes {
		if outcome.err != nil {
			t.Fatalf("concurrent HTTP transfer error: %v", outcome.err)
		}
		switch outcome.statusCode {
		case http.StatusCreated:
			successes++
		case http.StatusUnprocessableEntity:
			failures++
		default:
			t.Fatalf("unexpected HTTP status %d: %s", outcome.statusCode, outcome.body)
		}
	}
	if successes != 1 || failures != 1 {
		t.Fatalf("concurrent HTTP outcomes = %d successful, %d failed; want one each", successes, failures)
	}
	if got := walletBalance(t, ctx, pool, "api-source"); got != 20 {
		t.Errorf("source balance = %d, want 20", got)
	}
	destinationTotal := walletBalance(t, ctx, pool, "destination-a") + walletBalance(t, ctx, pool, "destination-b")
	if destinationTotal != 80 {
		t.Errorf("destination total = %d, want 80", destinationTotal)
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

func TestPostgresTransferAPIInsufficientFundsFailureIsDurable(t *testing.T) {
	ctx, pool, api := newTransferAPI(t)
	seedWallet(t, ctx, pool, "api-source", 5)
	seedWallet(t, ctx, pool, "api-destination", 0)

	request := domain.TransferRequest{
		IdempotencyKey: "api-insufficient",
		FromWalletID:   "api-source",
		ToWalletID:     "api-destination",
		Amount:         10,
	}
	first := postTransfer(t, ctx, api, request)
	assertAPIResponse(t, first, http.StatusUnprocessableEntity)
	assertAPIErrorCode(t, first, "INSUFFICIENT_FUNDS")

	if _, err := pool.Exec(ctx, `UPDATE wallets SET balance = balance + 20 WHERE id = 'api-source'`); err != nil {
		t.Fatalf("fund source wallet: %v", err)
	}
	replay := postTransfer(t, ctx, api, request)
	assertSameAPIResponse(t, replay, first)
	changedNULReplay := postTransfer(t, ctx, api, domain.TransferRequest{
		IdempotencyKey: request.IdempotencyKey,
		FromWalletID:   "changed\x00wallet",
		ToWalletID:     "another\x00wallet",
		Amount:         999,
	})
	assertSameAPIResponse(t, changedNULReplay, first)
	if got := walletBalance(t, ctx, pool, "api-source"); got != 25 {
		t.Errorf("source balance after funding and replay = %d, want 25", got)
	}
	if got := walletBalance(t, ctx, pool, "api-destination"); got != 0 {
		t.Errorf("destination balance = %d, want 0", got)
	}
	if got := rowCount(t, ctx, pool, `SELECT count(*) FROM ledger_entries`); got != 0 {
		t.Errorf("ledger entries = %d, want 0", got)
	}
	if got := rowCount(t, ctx, pool, `SELECT count(*) FROM transfers WHERE idempotency_key = $1 AND status = 'FAILED'`, request.IdempotencyKey); got != 1 {
		t.Errorf("failed transfer count = %d, want 1", got)
	}
}

func TestPostgresTransferAPIRejectsUnsupportedWalletIDAfterReservation(t *testing.T) {
	ctx, pool, api := newTransferAPI(t)
	seedWallet(t, ctx, pool, "nul-source", 100)
	seedWallet(t, ctx, pool, "nul-destination", 0)

	request := domain.TransferRequest{
		IdempotencyKey: "unsupported-wallet-id",
		FromWalletID:   "nul\x00source",
		ToWalletID:     "nul-destination",
		Amount:         10,
	}
	first := postTransfer(t, ctx, api, request)
	assertAPIResponse(t, first, http.StatusUnprocessableEntity)
	assertAPIErrorCode(t, first, "INVALID_WALLET_ID")
	if got := rowCount(t, ctx, pool, `SELECT count(*) FROM idempotency_records WHERE idempotency_key = $1 AND completed_at IS NOT NULL`, request.IdempotencyKey); got != 1 {
		t.Errorf("completed idempotency record count = %d, want 1", got)
	}
	if got := rowCount(t, ctx, pool, `SELECT count(*) FROM transfers WHERE idempotency_key = $1`, request.IdempotencyKey); got != 0 {
		t.Errorf("transfer count = %d, want 0", got)
	}
	if got := rowCount(t, ctx, pool, `SELECT count(*) FROM ledger_entries`); got != 0 {
		t.Errorf("ledger entry count = %d, want 0", got)
	}
	if got := walletBalance(t, ctx, pool, "nul-source"); got != 100 {
		t.Errorf("source balance = %d, want 100", got)
	}
	if got := walletBalance(t, ctx, pool, "nul-destination"); got != 0 {
		t.Errorf("destination balance = %d, want 0", got)
	}

	replay := postTransfer(t, ctx, api, domain.TransferRequest{
		IdempotencyKey: request.IdempotencyKey,
		FromWalletID:   "another\x00unsupported",
		ToWalletID:     "nul-destination",
		Amount:         1,
	})
	assertSameAPIResponse(t, replay, first)
}

func TestPostgresTransferAPIRejectsApproximatelyFourKiBIdempotencyKeyWithoutSideEffects(t *testing.T) {
	ctx, pool, api := newTransferAPI(t)
	seedWallet(t, ctx, pool, "large-key-source", 100)
	seedWallet(t, ctx, pool, "large-key-destination", 0)

	randomBytes := make([]byte, 3*1024)
	if _, err := rand.Read(randomBytes); err != nil {
		t.Fatalf("generate oversized key: %v", err)
	}
	key := base64.RawURLEncoding.EncodeToString(randomBytes)
	if len(key) < 4*1024 {
		t.Fatalf("generated key has %d bytes, want approximately 4 KiB", len(key))
	}
	response := postTransfer(t, ctx, api, domain.TransferRequest{
		IdempotencyKey: key,
		FromWalletID:   "large-key-source",
		ToWalletID:     "large-key-destination",
		Amount:         10,
	})
	assertAPIResponse(t, response, http.StatusBadRequest)
	if got := rowCount(t, ctx, pool, `SELECT count(*) FROM idempotency_records`); got != 0 {
		t.Errorf("idempotency record count = %d, want 0", got)
	}
	if got := rowCount(t, ctx, pool, `SELECT count(*) FROM transfers`); got != 0 {
		t.Errorf("transfer count = %d, want 0", got)
	}
	if got := rowCount(t, ctx, pool, `SELECT count(*) FROM ledger_entries`); got != 0 {
		t.Errorf("ledger entry count = %d, want 0", got)
	}
	if got := walletBalance(t, ctx, pool, "large-key-source"); got != 100 {
		t.Errorf("source balance = %d, want 100", got)
	}
	if got := walletBalance(t, ctx, pool, "large-key-destination"); got != 0 {
		t.Errorf("destination balance = %d, want 0", got)
	}
}

func TestPostgresTransferAPIRollsBackOnDatabaseFailureAndRetriesSafely(t *testing.T) {
	ctx, pool, api := newTransferAPI(t)
	seedWallet(t, ctx, pool, "api-source", 50)
	seedWallet(t, ctx, pool, "api-destination", 0)
	createCreditRejectionTrigger(t, ctx, pool)

	request := domain.TransferRequest{
		IdempotencyKey: "api-retry-after-failure",
		FromWalletID:   "api-source",
		ToWalletID:     "api-destination",
		Amount:         20,
	}
	failedAttempt := postTransfer(t, ctx, api, request)
	assertAPIResponse(t, failedAttempt, http.StatusServiceUnavailable)
	if strings.Contains(failedAttempt.Body.String(), "injected") || strings.Contains(failedAttempt.Body.String(), "P0001") {
		t.Fatalf("HTTP response leaked database error: %s", failedAttempt.Body)
	}
	if !strings.Contains(failedAttempt.Body.String(), "same idempotency key") {
		t.Errorf("HTTP response did not explain safe retry: %s", failedAttempt.Body)
	}
	if got := walletBalance(t, ctx, pool, "api-source"); got != 50 {
		t.Errorf("source balance after rollback = %d, want 50", got)
	}
	if got := walletBalance(t, ctx, pool, "api-destination"); got != 0 {
		t.Errorf("destination balance after rollback = %d, want 0", got)
	}
	if got := rowCount(t, ctx, pool, `SELECT count(*) FROM idempotency_records WHERE idempotency_key = $1`, request.IdempotencyKey); got != 0 {
		t.Errorf("idempotency records after rollback = %d, want 0", got)
	}
	if got := rowCount(t, ctx, pool, `SELECT count(*) FROM ledger_entries`); got != 0 {
		t.Errorf("ledger entries after rollback = %d, want 0", got)
	}

	if _, err := pool.Exec(ctx, `DROP TRIGGER reject_credit_for_test ON ledger_entries`); err != nil {
		t.Fatalf("drop injected failure trigger: %v", err)
	}
	if _, err := pool.Exec(ctx, `DROP FUNCTION reject_credit_for_test()`); err != nil {
		t.Fatalf("drop injected failure function: %v", err)
	}

	retry := postTransfer(t, ctx, api, request)
	assertAPIResponse(t, retry, http.StatusCreated)
	if got := walletBalance(t, ctx, pool, "api-source"); got != 30 {
		t.Errorf("source balance after retry = %d, want 30", got)
	}
	if got := walletBalance(t, ctx, pool, "api-destination"); got != 20 {
		t.Errorf("destination balance after retry = %d, want 20", got)
	}
	if got := rowCount(t, ctx, pool, `SELECT count(*) FROM transfers WHERE idempotency_key = $1`, request.IdempotencyKey); got != 1 {
		t.Errorf("transfer count after retry = %d, want 1", got)
	}
	if got := rowCount(t, ctx, pool, `SELECT count(*) FROM ledger_entries`); got != 2 {
		t.Errorf("ledger entries after retry = %d, want 2", got)
	}
}

type apiOutcome struct {
	statusCode  int
	contentType string
	body        []byte
	err         error
}

func newTransferAPI(t *testing.T) (context.Context, *pgxpool.Pool, http.Handler) {
	t.Helper()
	ctx, pool := newIsolatedPostgresPool(t)
	if err := migrations.Apply(ctx, pool); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	transferService := service.New(repository.New(pool))
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	mux := http.NewServeMux()
	mux.Handle("/transfers", handler.NewTransferHandler(transferService, logger))
	return ctx, pool, mux
}

func postTransfer(t *testing.T, ctx context.Context, api http.Handler, request domain.TransferRequest) *httptest.ResponseRecorder {
	t.Helper()
	body, err := json.Marshal(request)
	if err != nil {
		t.Fatalf("marshal test transfer request: %v", err)
	}
	httpRequest := httptest.NewRequestWithContext(ctx, http.MethodPost, "/transfers", bytes.NewReader(body))
	httpRequest.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	api.ServeHTTP(response, httpRequest)
	return response
}

func concurrentlyPostTransfers(ctx context.Context, api http.Handler, requests []domain.TransferRequest) []apiOutcome {
	start := make(chan struct{})
	var ready sync.WaitGroup
	ready.Add(len(requests))
	outcomes := make(chan apiOutcome, len(requests))

	for _, request := range requests {
		request := request
		go func() {
			ready.Done()
			<-start
			callCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			body, err := json.Marshal(request)
			if err != nil {
				outcomes <- apiOutcome{err: err}
				return
			}
			httpRequest := httptest.NewRequestWithContext(callCtx, http.MethodPost, "/transfers", bytes.NewReader(body))
			httpRequest.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()
			api.ServeHTTP(response, httpRequest)
			outcomes <- apiOutcome{
				statusCode:  response.Code,
				contentType: response.Header().Get("Content-Type"),
				body:        append([]byte(nil), response.Body.Bytes()...),
			}
		}()
	}
	ready.Wait()
	close(start)

	results := make([]apiOutcome, 0, len(requests))
	for range requests {
		results = append(results, <-outcomes)
	}
	return results
}

func assertAPIResponse(t *testing.T, response *httptest.ResponseRecorder, wantStatus int) {
	t.Helper()
	if response.Code != wantStatus {
		t.Fatalf("HTTP status = %d, want %d; body=%s", response.Code, wantStatus, response.Body)
	}
	if got := response.Header().Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", got)
	}
}

func assertSameAPIResponse(t *testing.T, got, want *httptest.ResponseRecorder) {
	t.Helper()
	if got.Code != want.Code || !bytes.Equal(got.Body.Bytes(), want.Body.Bytes()) {
		t.Fatalf("HTTP replay differs: first=(%d,%q) replay=(%d,%q)",
			want.Code, want.Body.Bytes(), got.Code, got.Body.Bytes())
	}
}

func assertAPIErrorCode(t *testing.T, response *httptest.ResponseRecorder, wantCode string) {
	t.Helper()
	var body struct {
		Status domain.TransferStatus   `json:"status"`
		Error  *domain.TransferFailure `json:"error"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode API failure response: %v", err)
	}
	if body.Status != domain.TransferStatusFailed || body.Error == nil || body.Error.Code != wantCode {
		t.Fatalf("API failure response = %+v, want FAILED with code %s", body, wantCode)
	}
}

func createCreditRejectionTrigger(t *testing.T, ctx context.Context, pool *pgxpool.Pool) {
	t.Helper()
	if _, err := pool.Exec(ctx, `
		CREATE FUNCTION reject_credit_for_test() RETURNS TRIGGER
		LANGUAGE plpgsql AS $$
		BEGIN
			IF NEW.entry_type = 'CREDIT' THEN
				RAISE EXCEPTION 'injected database failure' USING ERRCODE = 'P0001';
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
}
