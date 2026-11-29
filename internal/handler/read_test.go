package handler_test

import (
	"encoding/json"
	"net/http"
	"reflect"
	"testing"

	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/api"
)

func get(t *testing.T, r response, v any) {
	t.Helper()
	if r.status != http.StatusOK || r.header.Get("Content-Type") != "application/json" {
		t.Fatalf("got %d %s: %s", r.status, r.header.Get("Content-Type"), r.body)
	}
	if err := json.Unmarshal(r.body, v); err != nil {
		t.Fatal(err)
	}
}

func TestGetWallet_ReflectsACommittedTransferImmediately(t *testing.T) {
	srv, _ := newServer(t)
	post(t, srv, transferBody) // a -> b, 100

	var a, b api.Wallet
	get(t, do(t, srv, "GET", "/wallets/a", "", nil), &a)
	get(t, do(t, srv, "GET", "/wallets/b", "", nil), &b)
	if a.ID != "a" || a.Balance != 900 || a.Currency != "USD" || a.UpdatedAt.IsZero() {
		t.Fatalf("a = %+v, want 900 USD", a)
	}
	if b.Balance != 100 {
		t.Fatalf("b = %+v, want 100", b)
	}
}

func TestGetTransfer_MatchesTheCreateResponse(t *testing.T) {
	srv, _ := newServer(t)
	created := post(t, srv, transferBody)
	var fromPost api.Transfer
	if err := json.Unmarshal(created.body, &fromPost); err != nil {
		t.Fatal(err)
	}

	var fromGet api.Transfer
	get(t, do(t, srv, "GET", "/transfers/"+fromPost.ID, "", nil), &fromGet)
	if !reflect.DeepEqual(fromGet, fromPost) {
		t.Fatalf("GET differs from POST:\n%+v\n%+v", fromGet, fromPost)
	}
}

func TestGetTransfer_ShowsAStoredFailure(t *testing.T) {
	srv, _ := newServer(t)
	r := post(t, srv, `{"idempotencyKey":"k1","fromWalletId":"b","toWalletId":"a","amount":5}`)
	var p api.Problem
	if err := json.Unmarshal(r.body, &p); err != nil || p.Transfer == nil {
		t.Fatalf("422 body without transfer: %s", r.body)
	}
	var tr api.Transfer
	get(t, do(t, srv, "GET", "/transfers/"+p.Transfer.ID, "", nil), &tr)
	if tr.Status != "FAILED" || tr.FailureReason == nil || *tr.FailureReason != api.CodeInsufficientFunds {
		t.Fatalf("transfer = %+v, want FAILED/insufficient_funds", tr)
	}
}

func TestGetEndpoints_Errors(t *testing.T) {
	tests := []struct {
		name, method, path string
		wantStatus         int
		wantCode           string
	}{
		{"unknown wallet", "GET", "/wallets/ghost", 404, api.CodeWalletNotFound},
		{"system wallet is internal", "GET", "/wallets/system_usd", 404, api.CodeWalletNotFound},
		{"unknown transfer", "GET", "/transfers/00000000-0000-0000-0000-000000000000", 404, api.CodeTransferNotFound},
		{"malformed transfer id", "GET", "/transfers/not-a-uuid", 404, api.CodeTransferNotFound},
		// Postgres text cannot hold NUL or invalid UTF-8; these used to reach the
		// database and come back as 500.
		{"NUL in a wallet id", "GET", "/wallets/a%00", 404, api.CodeWalletNotFound},
		{"invalid UTF-8 in a wallet id", "GET", "/wallets/%FF", 404, api.CodeWalletNotFound},
		{"NUL in a transfer id", "GET", "/transfers/%00", 404, api.CodeTransferNotFound},
		{"invalid UTF-8 in a transfer id", "GET", "/transfers/%FF", 404, api.CodeTransferNotFound},
		{"POST to a wallet", "POST", "/wallets/a", 405, api.CodeMethodNotAllowed},
		{"DELETE a transfer", "DELETE", "/transfers/00000000-0000-0000-0000-000000000000", 405, api.CodeMethodNotAllowed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, _ := newServer(t)
			r := do(t, srv, tt.method, tt.path, "", nil)
			if r.status != tt.wantStatus || problemCode(t, r) != tt.wantCode {
				t.Fatalf("got %d %s, want %d %s", r.status, r.body, tt.wantStatus, tt.wantCode)
			}
			if tt.wantStatus == 405 && r.header.Get("Allow") != "GET" {
				t.Fatalf("Allow = %q, want GET", r.header.Get("Allow"))
			}
		})
	}
}
