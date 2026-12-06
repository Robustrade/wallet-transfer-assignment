package router_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"wallet-transfer-app/version1/internal/router"
	"wallet-transfer-app/version1/internal/testdb"
	"wallet-transfer-app/version1/internal/wallet/transaction"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

var pool *pgxpool.Pool

// TestMain opens the test database if TEST_DATABASE_URL is set. Without it,
// pool stays nil: the database tests skip and the fake-service tests still run.
func TestMain(m *testing.M) {
	p, err := testdb.Open("router_test")
	if err != nil && !errors.Is(err, testdb.ErrNoDatabase) {
		fmt.Println("open test database:", err)
		os.Exit(1)
	}
	pool = p
	gin.SetMode(gin.TestMode)
	code := m.Run()
	if pool != nil {
		pool.Close()
	}
	os.Exit(code)
}

func newServer(t *testing.T) http.Handler {
	t.Helper()
	if pool == nil {
		t.Skip(testdb.ErrNoDatabase)
	}
	testdb.Reset(t, pool)
	return router.NewRouter(transaction.NewWalletTransfer(pool))
}

func post(t *testing.T, srv http.Handler, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/transfers", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	return rec
}

func transferBody(key string, source, destination uuid.UUID, amount int) string {
	return fmt.Sprintf(`{"idempotency_key":%q,"source_account_id":%q,"destination_account_id":%q,"amount":%d}`, key, source, destination, amount)
}

func TestPostTransfers_CreatesTransfer(t *testing.T) {
	srv := newServer(t)
	a := testdb.NewWallet(t, pool, 1000, "INR", "ACTIVE")
	b := testdb.NewWallet(t, pool, 500, "INR", "ACTIVE")

	rec := post(t, srv, transferBody("abc123", a, b, 100))

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d; body: %s", rec.Code, http.StatusCreated, rec.Body)
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("response is not JSON: %v; body: %s", err, rec.Body)
	}
	if body["status"] != "PROCESSED" {
		t.Errorf("status field = %v, want PROCESSED; body: %s", body["status"], rec.Body)
	}
	if got := testdb.Balance(t, pool, a); got != 900 {
		t.Errorf("source balance = %d, want 900", got)
	}
}

func TestPostTransfers_RetryReturnsOriginalResponse(t *testing.T) {
	srv := newServer(t)
	a := testdb.NewWallet(t, pool, 1000, "INR", "ACTIVE")
	b := testdb.NewWallet(t, pool, 500, "INR", "ACTIVE")
	body := transferBody("abc123", a, b, 100)

	first := post(t, srv, body)
	retry := post(t, srv, body)

	if retry.Code != first.Code || retry.Body.String() != first.Body.String() {
		t.Errorf("retry = %d %s\nwant the original %d %s", retry.Code, retry.Body, first.Code, first.Body)
	}
	if got := testdb.Balance(t, pool, a); got != 900 {
		t.Errorf("source balance = %d, want 900 (debited once)", got)
	}
}

func TestPostTransfers_RejectsInvalidRequests(t *testing.T) {
	srv := newServer(t)
	a := testdb.NewWallet(t, pool, 1000, "INR", "ACTIVE")
	b := testdb.NewWallet(t, pool, 500, "INR", "ACTIVE")

	tests := map[string]string{
		"malformed JSON":                 `{"idempotency_key":`,
		"missing idempotency_key":        fmt.Sprintf(`{"source_account_id":%q,"destination_account_id":%q,"amount":100}`, a, b),
		"missing source_account_id":      fmt.Sprintf(`{"idempotency_key":"k","destination_account_id":%q,"amount":100}`, b),
		"missing destination_account_id": fmt.Sprintf(`{"idempotency_key":"k","source_account_id":%q,"amount":100}`, a),
		"account id is not a UUID":       fmt.Sprintf(`{"idempotency_key":"k","source_account_id":"wallet_1","destination_account_id":%q,"amount":100}`, b),
		"missing amount":                 fmt.Sprintf(`{"idempotency_key":"k","source_account_id":%q,"destination_account_id":%q}`, a, b),
		"zero amount":                    transferBody("k", a, b, 0),
		"negative amount":                transferBody("k", a, b, -100),
		"same wallet":                    transferBody("k", a, a, 100),
		"blank idempotency_key":          transferBody("   ", a, b, 100),
		"idempotency_key too long":       transferBody(strings.Repeat("k", 256), a, b, 100),
		"NUL in idempotency_key":         fmt.Sprintf(`{"idempotency_key":"a\u0000b","source_account_id":%q,"destination_account_id":%q,"amount":100}`, a, b),
		"amount above the bigint range":  fmt.Sprintf(`{"idempotency_key":"k","source_account_id":%q,"destination_account_id":%q,"amount":9223372036854775808}`, a, b),
	}
	for name, body := range tests {
		t.Run(name, func(t *testing.T) {
			if rec := post(t, srv, body); rec.Code != http.StatusBadRequest {
				t.Errorf("status = %d, want %d; body: %s", rec.Code, http.StatusBadRequest, rec.Body)
			}
		})
	}
	if got := testdb.Balance(t, pool, a); got != 1000 {
		t.Errorf("source balance = %d, want 1000 (no invalid request may move money)", got)
	}
}
