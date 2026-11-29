package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/domain"
)

// FuzzDecodeTransferRequest feeds arbitrary bodies and header keys to the
// decoder. Properties:
//   - it never panics;
//   - a rejection is always a client error (400, 413 or 415), never a 5xx;
//   - an accepted body round-trips: encoding the decoded request back to
//     JSON and decoding it again gives the same request and fingerprint.
//
// `go test` runs the seed corpus; `go test -fuzz=FuzzDecodeTransferRequest`
// explores further.
func FuzzDecodeTransferRequest(f *testing.F) {
	seeds := []struct{ body, header string }{
		{`{"idempotencyKey":"abc123","fromWalletId":"wallet_1","toWalletId":"wallet_2","amount":100}`, ""},
		{`{"fromWalletId":"a","toWalletId":"b","amount":1,"metadata":{"k":"v"}}`, "hdr-key"},
		{`{"idempotencyKey":"k","fromWalletId":"a","toWalletId":"b","amount":9223372036854775807,"currency":"USD"}`, "k"},
		{`{"idempotencyKey":"k","amount":-0}`, ""},
		{`{"amount":1e2}`, ""},
		{`{"amount":"100"}`, ""},
		{`{"metadata":{"a":{"b":"c"}}}`, ""},
		{`{"idempotencyKey":"\u0000"}`, ""},
		{`{} {}`, ""},
		{`[`, ""},
		{``, ""},
		{`null`, ""},
		{`{"idempotencyKey":"é","fromWalletId":"a","toWalletId":"b","amount":1}`, "é"},
	}
	for _, s := range seeds {
		f.Add(s.body, s.header)
	}

	f.Fuzz(func(t *testing.T, body, header string) {
		r := newFuzzRequest(body, header)
		req, err := decodeTransferRequest(httptest.NewRecorder(), r)
		if err != nil {
			p := errorProblem(err)
			if p.Status != 400 && p.Status != 413 && p.Status != 415 {
				t.Fatalf("decode error mapped to %d (%v); client input must never cause a server error", p.Status, err)
			}
			return
		}

		// Validation must not panic on anything the decoder accepts. Only
		// requests that pass it are ever fingerprinted and stored, so the
		// round-trip property is checked for those.
		if req.Validate() != nil {
			return
		}
		again, err := decodeTransferRequest(httptest.NewRecorder(), newFuzzRequest(encode(t, req), ""))
		if err != nil {
			t.Fatalf("re-encoded valid request rejected: %v", err)
		}
		if !reflect.DeepEqual(normalize(again), normalize(req)) {
			t.Fatalf("round trip changed the request:\n%+v\n%+v", req, again)
		}
		if domain.Fingerprint(again) != domain.Fingerprint(req) {
			t.Fatal("round trip changed the fingerprint")
		}
	})
}

func newFuzzRequest(body, header string) *http.Request {
	r := httptest.NewRequest("POST", "/transfers", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	if header != "" {
		r.Header.Set(IdempotencyKeyHeader, header)
	}
	return r
}

func encode(t *testing.T, req domain.TransferRequest) string {
	t.Helper()
	b, err := json.Marshal(map[string]any{
		"idempotencyKey": req.IdempotencyKey,
		"fromWalletId":   req.FromWalletID,
		"toWalletId":     req.ToWalletID,
		"amount":         req.Amount,
		"currency":       req.Currency,
		"metadata":       req.Metadata,
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// normalize treats absent and empty metadata as equal, as the fingerprint does.
func normalize(r domain.TransferRequest) domain.TransferRequest {
	if len(r.Metadata) == 0 {
		r.Metadata = nil
	}
	return r
}
