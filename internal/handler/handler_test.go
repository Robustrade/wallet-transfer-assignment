package handler_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/api"
	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/domain"
	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/handler"
	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/repository/postgres"
	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/service"
	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/testutil/invariants"
	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/testutil/testdb"
)

// newServer runs the real stack (handler, service, Postgres) behind an
// httptest server. Wallet a holds 1000 USD, b is empty, eur holds EUR.
func newServer(t *testing.T) (*httptest.Server, *pgxpool.Pool) {
	t.Helper()
	db := testdb.New(t)
	svc := service.NewTransferService(postgres.ServiceStore{Store: postgres.NewStore(db)})
	ctx := context.Background()
	for _, w := range []struct {
		id       domain.WalletID
		kind     domain.WalletKind
		currency domain.Currency
	}{
		{"system_usd", domain.WalletKindSystem, "USD"},
		{"a", domain.WalletKindUser, "USD"},
		{"b", domain.WalletKindUser, "USD"},
		{"eur", domain.WalletKindUser, "EUR"},
	} {
		if _, err := svc.CreateWallet(ctx, w.id, w.kind, w.currency); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := svc.Fund(ctx, "seed-a", "a", 1000); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(handler.New(svc, nil).Routes())
	t.Cleanup(func() {
		srv.Close()
		invariants.Assert(t, db)
	})
	return srv, db
}

type response struct {
	status int
	header http.Header
	body   []byte
}

func do(t *testing.T, srv *httptest.Server, method, path, body string, headers map[string]string) response {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), method, srv.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return response{resp.StatusCode, resp.Header, b}
}

func post(t *testing.T, srv *httptest.Server, body string) response {
	t.Helper()
	return do(t, srv, http.MethodPost, "/transfers", body, nil)
}

func problemCode(t *testing.T, r response) string {
	t.Helper()
	if ct := r.header.Get("Content-Type"); ct != api.ProblemContentType {
		t.Fatalf("Content-Type = %q, want %s (body %s)", ct, api.ProblemContentType, r.body)
	}
	var p api.Problem
	if err := json.Unmarshal(r.body, &p); err != nil {
		t.Fatalf("decode problem %s: %v", r.body, err)
	}
	if p.Status != r.status {
		t.Fatalf("problem status %d differs from HTTP status %d", p.Status, r.status)
	}
	return p.Code
}

const transferBody = `{"idempotencyKey":"abc123","fromWalletId":"a","toWalletId":"b","amount":100,"metadata":{"x":"1","y":"2"}}`

func TestPostTransfer_Created(t *testing.T) {
	srv, _ := newServer(t)
	r := post(t, srv, transferBody)
	if r.status != http.StatusCreated || r.header.Get("Content-Type") != "application/json" {
		t.Fatalf("got %d %s: %s", r.status, r.header.Get("Content-Type"), r.body)
	}
	if r.header.Get(handler.ReplayedHeader) != "" {
		t.Fatal("a first response must not be marked as replayed")
	}
	var tr api.Transfer
	if err := json.Unmarshal(r.body, &tr); err != nil {
		t.Fatal(err)
	}
	if tr.Status != "PROCESSED" || tr.Amount != 100 || tr.IdempotencyKey != "abc123" || tr.Metadata["y"] != "2" {
		t.Fatalf("unexpected body %s", r.body)
	}
}

// The request fingerprint is computed from decoded values, so the same
// request written differently is still the same request.
func TestPostTransfer_EquivalentBodiesReplay(t *testing.T) {
	variants := map[string]struct {
		body    string
		headers map[string]string
	}{
		"whitespace and newlines":      {body: "{\n  \"idempotencyKey\" : \"abc123\",\n\t\"fromWalletId\":\"a\" , \"toWalletId\":\"b\",\n  \"amount\" : 100 ,\"metadata\":{ \"x\":\"1\", \"y\":\"2\" } }\n"},
		"field and metadata key order": {body: `{"metadata":{"y":"2","x":"1"},"amount":100,"toWalletId":"b","fromWalletId":"a","idempotencyKey":"abc123"}`},
		"key in the header instead":    {body: `{"fromWalletId":"a","toWalletId":"b","amount":100,"metadata":{"x":"1","y":"2"}}`, headers: map[string]string{handler.IdempotencyKeyHeader: "abc123"}},
		"key in header and body":       {body: transferBody, headers: map[string]string{handler.IdempotencyKeyHeader: "abc123"}},
	}
	for name, v := range variants {
		t.Run(name, func(t *testing.T) {
			srv, db := newServer(t)
			first := post(t, srv, transferBody)
			again := do(t, srv, http.MethodPost, "/transfers", v.body, v.headers)
			if again.status != first.status || !bytes.Equal(again.body, first.body) {
				t.Fatalf("not a replay:\nfirst %d %s\nagain %d %s", first.status, first.body, again.status, again.body)
			}
			if again.header.Get(handler.ReplayedHeader) != "true" {
				t.Fatal("replay must carry Idempotent-Replayed: true")
			}
			var n int
			if err := db.QueryRow(context.Background(), `SELECT count(*) FROM transfers WHERE idempotency_key = 'abc123'`).Scan(&n); err != nil || n != 1 {
				t.Fatalf("%d transfers (%v), want 1", n, err)
			}
		})
	}
}

func TestPostTransfer_Errors(t *testing.T) {
	tests := []struct {
		name       string
		method     string
		path       string
		body       string
		headers    map[string]string
		wantStatus int
		wantCode   string
	}{
		{"insufficient funds", "POST", "/transfers", `{"idempotencyKey":"k1","fromWalletId":"b","toWalletId":"a","amount":1}`, nil, 422, api.CodeInsufficientFunds},
		{"currency mismatch", "POST", "/transfers", `{"idempotencyKey":"k1","fromWalletId":"a","toWalletId":"eur","amount":1}`, nil, 422, api.CodeCurrencyMismatch},
		{"unknown wallet", "POST", "/transfers", `{"idempotencyKey":"k1","fromWalletId":"a","toWalletId":"ghost","amount":1}`, nil, 404, api.CodeWalletNotFound},
		{"system wallet", "POST", "/transfers", `{"idempotencyKey":"k1","fromWalletId":"system_usd","toWalletId":"a","amount":1}`, nil, 403, api.CodeSystemWalletForbidden},
		{"same wallet", "POST", "/transfers", `{"idempotencyKey":"k1","fromWalletId":"a","toWalletId":"a","amount":1}`, nil, 400, domain.CodeSameWallet},
		{"zero amount", "POST", "/transfers", `{"idempotencyKey":"k1","fromWalletId":"a","toWalletId":"b","amount":0}`, nil, 400, domain.CodeInvalidAmount},
		{"missing key", "POST", "/transfers", `{"fromWalletId":"a","toWalletId":"b","amount":1}`, nil, 400, domain.CodeMissingIdempotencyKey},
		{"header and body keys differ", "POST", "/transfers", transferBody, map[string]string{handler.IdempotencyKeyHeader: "zzz"}, 400, api.CodeIdempotencyKeyMismatch},
		{"wrong content type", "POST", "/transfers", transferBody, map[string]string{"Content-Type": "text/plain"}, 415, api.CodeUnsupportedMediaType},
		{"NUL in a metadata value", "POST", "/transfers", `{"idempotencyKey":"k1","fromWalletId":"a","toWalletId":"b","amount":1,"metadata":{"note":"a\u0000b"}}`, nil, 400, domain.CodeInvalidMetadata},
		{"NUL in the idempotency key", "POST", "/transfers", `{"idempotencyKey":"k\u00001","fromWalletId":"a","toWalletId":"b","amount":1}`, nil, 400, domain.CodeInvalidIdempotencyKey},
		{"metadata over the DB size limit", "POST", "/transfers", eightLongValuesBody(), nil, 400, domain.CodeInvalidMetadata},
		{"wrong method", "GET", "/transfers", "", nil, 405, api.CodeMethodNotAllowed},
		{"unknown path", "POST", "/transferz", transferBody, nil, 404, api.CodeNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, _ := newServer(t)
			r := do(t, srv, tt.method, tt.path, tt.body, tt.headers)
			if r.status != tt.wantStatus {
				t.Fatalf("status = %d, want %d: %s", r.status, tt.wantStatus, r.body)
			}
			if code := problemCode(t, r); code != tt.wantCode {
				t.Fatalf("code = %s, want %s", code, tt.wantCode)
			}
			if tt.wantStatus == 405 && r.header.Get("Allow") != "POST" {
				t.Fatalf("Allow = %q, want POST", r.header.Get("Allow"))
			}
		})
	}
}

func TestPostTransfer_KeyReusedWithDifferentRequest(t *testing.T) {
	srv, _ := newServer(t)
	post(t, srv, transferBody)
	r := post(t, srv, strings.Replace(transferBody, `"amount":100`, `"amount":101`, 1))
	if r.status != http.StatusUnprocessableEntity || problemCode(t, r) != api.CodeIdempotencyKeyReused {
		t.Fatalf("got %d %s, want 422 idempotency_key_reused", r.status, r.body)
	}
}

func TestPostTransfer_StoredFailureReplays(t *testing.T) {
	srv, _ := newServer(t)
	body := `{"idempotencyKey":"k1","fromWalletId":"b","toWalletId":"a","amount":1}`
	first := post(t, srv, body)
	again := post(t, srv, body)
	if first.status != 422 || again.status != 422 || !bytes.Equal(first.body, again.body) ||
		again.header.Get(handler.ReplayedHeader) != "true" || again.header.Get("Content-Type") != api.ProblemContentType {
		t.Fatalf("stored failure did not replay:\n%d %s\n%d %s", first.status, first.body, again.status, again.body)
	}
}

func TestPostTransfer_DatabaseDownIs503(t *testing.T) {
	cfg, err := pgxpool.ParseConfig("postgres://nobody@127.0.0.1:1/none?connect_timeout=1")
	if err != nil {
		t.Fatal(err)
	}
	pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	svc := service.NewTransferService(postgres.ServiceStore{Store: postgres.NewStore(pool)})
	srv := httptest.NewServer(handler.New(svc, nil).Routes())
	defer srv.Close()

	r := post(t, srv, transferBody)
	if r.status != http.StatusServiceUnavailable || problemCode(t, r) != api.CodeServiceUnavailable {
		t.Fatalf("got %d %s, want 503", r.status, r.body)
	}
	if r.header.Get("Retry-After") == "" {
		t.Fatal("503 must carry Retry-After")
	}
}

// eightLongValuesBody passes every per-field metadata limit, and its compact
// JSON fits in 4096 bytes, but Postgres's text form of it does not.
func eightLongValuesBody() string {
	var b strings.Builder
	b.WriteString(`{"idempotencyKey":"k1","fromWalletId":"a","toWalletId":"b","amount":1,"metadata":{`)
	for i := range 8 {
		if i > 0 {
			b.WriteString(",")
		}
		fmt.Fprintf(&b, `"key%02d":"%s"`, i, strings.Repeat("v", domain.MaxMetadataValueLen))
	}
	b.WriteString("}}")
	return b.String()
}
