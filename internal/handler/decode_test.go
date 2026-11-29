package handler

import (
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/api"
	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/domain"
)

func newRequest(body string, headers map[string]string) *http.Request {
	r := httptest.NewRequest(http.MethodPost, "/transfers", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	return r
}

func decode(body string, headers map[string]string) (domain.TransferRequest, error) {
	return decodeTransferRequest(httptest.NewRecorder(), newRequest(body, headers))
}

const validBody = `{"idempotencyKey":"abc123","fromWalletId":"wallet_1","toWalletId":"wallet_2","amount":100}`

func TestDecode_ValidRequest(t *testing.T) {
	got, err := decode(`{"idempotencyKey":"abc123","fromWalletId":"wallet_1","toWalletId":"wallet_2",
	                     "amount":100,"currency":"USD","metadata":{"orderId":"ord_789"}}`, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := domain.TransferRequest{
		IdempotencyKey: "abc123", FromWalletID: "wallet_1", ToWalletID: "wallet_2",
		Amount: 100, Currency: "USD", Metadata: map[string]string{"orderId": "ord_789"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

func TestDecode_IdempotencyKeySources(t *testing.T) {
	noKey := `{"fromWalletId":"a","toWalletId":"b","amount":1}`
	tests := []struct {
		name     string
		body     string
		header   string
		wantKey  string
		wantCode string
	}{
		{"body only", validBody, "", "abc123", ""},
		{"header only", noKey, "from-header", "from-header", ""},
		{"both equal", validBody, "abc123", "abc123", ""},
		{"both differ", validBody, "other", "", api.CodeIdempotencyKeyMismatch},
		{"neither (validation reports it missing)", noKey, "", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			headers := map[string]string{}
			if tt.header != "" {
				headers[IdempotencyKeyHeader] = tt.header
			}
			got, err := decode(tt.body, headers)
			assertCode(t, err, tt.wantCode)
			if err == nil && got.IdempotencyKey != tt.wantKey {
				t.Fatalf("key = %q, want %q", got.IdempotencyKey, tt.wantKey)
			}
		})
	}
}

func TestDecode_RejectsBadInput(t *testing.T) {
	tests := []struct {
		name       string
		body       string
		wantStatus int
		wantCode   string
	}{
		{"empty body", ``, 400, api.CodeInvalidJSON},
		{"malformed JSON", `{"amount":`, 400, api.CodeInvalidJSON},
		{"not an object", `[1,2]`, 400, api.CodeInvalidJSON},
		{"trailing garbage", validBody + `x`, 400, api.CodeInvalidJSON},
		{"second object", validBody + validBody, 400, api.CodeInvalidJSON},
		{"unknown field", `{"idempotencyKey":"k","fromWalletId":"a","toWalletId":"b","amount":1,"note":"x"}`, 400, api.CodeInvalidJSON},
		{"amount missing", `{"idempotencyKey":"k","fromWalletId":"a","toWalletId":"b"}`, 400, domain.CodeInvalidAmount},
		{"amount null", `{"idempotencyKey":"k","fromWalletId":"a","toWalletId":"b","amount":null}`, 400, domain.CodeInvalidAmount},
		{"amount as string", `{"idempotencyKey":"k","fromWalletId":"a","toWalletId":"b","amount":"100"}`, 400, domain.CodeInvalidAmount},
		{"amount decimal", `{"idempotencyKey":"k","fromWalletId":"a","toWalletId":"b","amount":100.5}`, 400, domain.CodeInvalidAmount},
		{"amount 100.0", `{"idempotencyKey":"k","fromWalletId":"a","toWalletId":"b","amount":100.0}`, 400, domain.CodeInvalidAmount},
		{"amount exponent", `{"idempotencyKey":"k","fromWalletId":"a","toWalletId":"b","amount":1e2}`, 400, domain.CodeInvalidAmount},
		{"amount leading zero", `{"idempotencyKey":"k","fromWalletId":"a","toWalletId":"b","amount":0100}`, 400, api.CodeInvalidJSON},
		{"amount over int64", fmt.Sprintf(`{"idempotencyKey":"k","fromWalletId":"a","toWalletId":"b","amount":%d0}`, int64(math.MaxInt64)), 400, domain.CodeInvalidAmount},
		{"amount bool", `{"idempotencyKey":"k","fromWalletId":"a","toWalletId":"b","amount":true}`, 400, domain.CodeInvalidAmount},
		{"wallet id as number", `{"idempotencyKey":"k","fromWalletId":5,"toWalletId":"b","amount":1}`, 400, domain.CodeInvalidWalletID},
		{"key as number", `{"idempotencyKey":7,"fromWalletId":"a","toWalletId":"b","amount":1}`, 400, domain.CodeInvalidIdempotencyKey},
		{"metadata with a number value", `{"idempotencyKey":"k","fromWalletId":"a","toWalletId":"b","amount":1,"metadata":{"n":1}}`, 400, domain.CodeInvalidMetadata},
		{"metadata nested", `{"idempotencyKey":"k","fromWalletId":"a","toWalletId":"b","amount":1,"metadata":{"n":{"x":"y"}}}`, 400, domain.CodeInvalidMetadata},
		{"metadata as array", `{"idempotencyKey":"k","fromWalletId":"a","toWalletId":"b","amount":1,"metadata":["x"]}`, 400, domain.CodeInvalidMetadata},
		{"metadata value null", `{"idempotencyKey":"k","fromWalletId":"a","toWalletId":"b","amount":1,"metadata":{"note":null}}`, 400, domain.CodeInvalidMetadata},
		// encoding/json matches field names case-insensitively and keeps the last
		// duplicate, so a gateway that reads "amount" would see 1 while we moved 999.
		{"field name in another case", `{"idempotencyKey":"k","fromWalletId":"a","toWalletId":"b","amount":1,"AMOUNT":999}`, 400, api.CodeInvalidJSON},
		{"only a case variant of a field", `{"idempotencyKey":"k","fromWalletId":"a","toWalletId":"b","Amount":1}`, 400, api.CodeInvalidJSON},
		{"duplicate field", `{"idempotencyKey":"k","fromWalletId":"a","toWalletId":"b","amount":1,"amount":999}`, 400, api.CodeInvalidJSON},
		{"duplicate metadata key", `{"idempotencyKey":"k","fromWalletId":"a","toWalletId":"b","amount":1,"metadata":{"x":"1","x":"2"}}`, 400, domain.CodeInvalidMetadata},
		{"body over 1 MB", `{"idempotencyKey":"` + strings.Repeat("k", MaxBodyBytes) + `"}`, 413, api.CodePayloadTooLarge},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := decode(tt.body, nil)
			p := errorProblem(err)
			if p.Status != tt.wantStatus || p.Code != tt.wantCode {
				t.Fatalf("got %d %s (%v), want %d %s", p.Status, p.Code, err, tt.wantStatus, tt.wantCode)
			}
		})
	}
}

func TestDecode_ContentType(t *testing.T) {
	for ct, ok := range map[string]bool{
		"application/json":                  true,
		"application/json; charset=utf-8":   true,
		"Application/JSON":                  true,
		"text/plain":                        false,
		"":                                  false,
		"application/x-www-form-urlencoded": false,
	} {
		r := newRequest(validBody, nil)
		r.Header.Set("Content-Type", ct)
		_, err := decodeTransferRequest(httptest.NewRecorder(), r)
		if ok && err != nil {
			t.Errorf("%q rejected: %v", ct, err)
		}
		if !ok && errorProblem(err).Status != http.StatusUnsupportedMediaType {
			t.Errorf("%q: got %v, want 415", ct, err)
		}
	}
}

func assertCode(t *testing.T, err error, want string) {
	t.Helper()
	if want == "" {
		if err != nil {
			t.Fatalf("unexpected error %v", err)
		}
		return
	}
	if got := errorProblem(err).Code; got != want {
		t.Fatalf("code = %s (%v), want %s", got, err, want)
	}
}

func TestErrorProblem_Mapping(t *testing.T) {
	tests := []struct {
		err        error
		wantStatus int
		wantCode   string
	}{
		{&domain.ValidationError{Code: domain.CodeSameWallet, Message: "x"}, 400, domain.CodeSameWallet},
		{fmt.Errorf("wrap: %w", domain.ErrWalletNotFound), 404, api.CodeWalletNotFound},
		{domain.ErrTransferNotFound, 404, api.CodeTransferNotFound},
		{domain.ErrSystemWalletForbidden, 403, api.CodeSystemWalletForbidden},
		{domain.ErrIdempotencyKeyReused, 422, api.CodeIdempotencyKeyReused},
		{domain.ErrOverflow, 422, domain.CodeInvalidAmount},
		{fmt.Errorf("%w: lock timeout", domain.ErrUnavailable), 503, api.CodeServiceUnavailable},
		{errors.New("pq: something internal"), 500, api.CodeInternalError},
	}
	for _, tt := range tests {
		p := errorProblem(tt.err)
		if p.Status != tt.wantStatus || p.Code != tt.wantCode {
			t.Errorf("%v -> %d %s, want %d %s", tt.err, p.Status, p.Code, tt.wantStatus, tt.wantCode)
		}
		if p.Status == 500 && p.Detail != "" {
			t.Errorf("a 500 must not leak details, got %q", p.Detail)
		}
		if !strings.HasPrefix(p.Type, "urn:wallet-transfer:problem:") || p.Title == "" {
			t.Errorf("problem %+v lacks type or title", p)
		}
	}
}

// A top-level "metadata": null means no metadata, the same as leaving the
// field out. Only a null inside the object is rejected.
func TestDecode_MetadataNullMeansNone(t *testing.T) {
	req, err := decode(`{"idempotencyKey":"k","fromWalletId":"a","toWalletId":"b","amount":1,"metadata":null}`, nil)
	if err != nil {
		t.Fatal(err)
	}
	if req.Metadata != nil {
		t.Fatalf("metadata = %v, want nil", req.Metadata)
	}
}

// A 503 can follow a lost COMMIT acknowledgement, after the transfer did
// commit. The response must not claim that nothing happened; it must tell
// the client the outcome is unconfirmed and to retry with the same key,
// which replays the stored result if the transfer went through.
func TestErrorProblem_UnavailableDoesNotClaimNothingHappened(t *testing.T) {
	p := errorProblem(fmt.Errorf("%w: connection reset during commit", domain.ErrUnavailable))
	if strings.Contains(p.Detail, "did not take effect") || !strings.Contains(p.Detail, "unconfirmed") ||
		!strings.Contains(p.Detail, "same idempotency key") {
		t.Fatalf("503 detail = %q", p.Detail)
	}
}
