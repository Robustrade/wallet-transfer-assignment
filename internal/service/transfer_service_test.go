package service_test

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"testing"

	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/api"
	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/domain"
)

func TestCreateTransfer_MovesMoneyAndRecordsTwoLegs(t *testing.T) {
	e := newEnv(t)
	req := request("k1", "a", "b", 300)
	req.Metadata = map[string]string{"orderId": "ord_789"}

	res, err := e.svc.CreateTransfer(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != http.StatusCreated || res.Replayed {
		t.Fatalf("result = %d replayed=%v, want 201 fresh", res.Status, res.Replayed)
	}
	tr := decodeTransfer(t, res.Body)
	if tr.Status != "PROCESSED" || tr.Amount != 300 || tr.Currency != "USD" || tr.FailureReason != nil ||
		tr.FromWalletID != "a" || tr.ToWalletID != "b" || tr.IdempotencyKey != "k1" || tr.ID == "" {
		t.Fatalf("unexpected body %s", res.Body)
	}
	if !reflect.DeepEqual(tr.Metadata, req.Metadata) {
		t.Fatalf("metadata = %v", tr.Metadata)
	}
	if got := e.balance(t, "a"); got != 700 {
		t.Fatalf("a = %d, want 700", got)
	}
	if got := e.balance(t, "b"); got != 300 {
		t.Fatalf("b = %d, want 300", got)
	}
	if n := e.count(t, `SELECT count(*) FROM ledger_entries WHERE transfer_id = $1`, tr.ID); n != 2 {
		t.Fatalf("ledger entries = %d, want 2", n)
	}
}

func TestCreateTransfer_ExactBalanceEmptiesTheWallet(t *testing.T) {
	e := newEnv(t)
	res, err := e.svc.CreateTransfer(context.Background(), request("k1", "a", "b", 1000))
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != http.StatusCreated || e.balance(t, "a") != 0 {
		t.Fatalf("status %d, a = %d; want 201 and 0", res.Status, e.balance(t, "a"))
	}
}

func TestCreateTransfer_InsufficientFundsIsAStoredFailure(t *testing.T) {
	e := newEnv(t)
	res, err := e.svc.CreateTransfer(context.Background(), request("k1", "a", "b", 1001))
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", res.Status)
	}
	p := decodeProblem(t, res.Body)
	if p.Code != api.CodeInsufficientFunds || p.Transfer == nil ||
		p.Transfer.Status != "FAILED" || p.Transfer.FailureReason == nil || *p.Transfer.FailureReason != "insufficient_funds" {
		t.Fatalf("unexpected body %s", res.Body)
	}
	if e.balance(t, "a") != 1000 || e.balance(t, "b") != 0 {
		t.Fatal("balances changed on a failed transfer")
	}
	if n := e.count(t, `SELECT count(*) FROM ledger_entries WHERE transfer_id = $1`, p.Transfer.ID); n != 0 {
		t.Fatalf("failed transfer has %d ledger entries", n)
	}
	if n := e.count(t, `SELECT count(*) FROM idempotency_records WHERE key = 'k1' AND response_status = 422`); n != 1 {
		t.Fatal("the failure must be stored for replay")
	}
}

func TestCreateTransfer_CurrencyMismatchIsStoredWithoutATransfer(t *testing.T) {
	tests := []struct {
		name string
		req  domain.TransferRequest
	}{
		{"wallets in different currencies", request("k1", "a", "eur", 10)},
		{"asserted currency differs from the wallets", func() domain.TransferRequest {
			r := request("k1", "a", "b", 10)
			r.Currency = "EUR"
			return r
		}()},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t)
			res, err := e.svc.CreateTransfer(context.Background(), tt.req)
			if err != nil {
				t.Fatal(err)
			}
			if res.Status != http.StatusUnprocessableEntity || decodeProblem(t, res.Body).Code != api.CodeCurrencyMismatch {
				t.Fatalf("result %d %s, want 422 currency_mismatch", res.Status, res.Body)
			}
			if n := e.count(t, `SELECT count(*) FROM transfers WHERE idempotency_key = 'k1'`); n != 0 {
				t.Fatalf("currency mismatch created %d transfers", n)
			}
			if n := e.count(t, `SELECT count(*) FROM idempotency_records WHERE key = 'k1' AND transfer_id IS NULL`); n != 1 {
				t.Fatal("the mismatch must be stored for replay, with no transfer")
			}
		})
	}
}

// Errors that are not business outcomes leave nothing behind, so the same
// key can be used again once the client fixes the request.
func TestCreateTransfer_RejectionsStoreNothing(t *testing.T) {
	tests := []struct {
		name    string
		req     domain.TransferRequest
		wantErr func(error) bool
	}{
		{"invalid amount", request("k1", "a", "b", 0), func(err error) bool {
			var ve *domain.ValidationError
			return errors.As(err, &ve) && ve.Code == domain.CodeInvalidAmount
		}},
		{"same wallet", request("k1", "a", "a", 10), func(err error) bool {
			var ve *domain.ValidationError
			return errors.As(err, &ve) && ve.Code == domain.CodeSameWallet
		}},
		{"unknown destination", request("k1", "a", "ghost", 10), func(err error) bool {
			return errors.Is(err, domain.ErrWalletNotFound)
		}},
		{"unknown source", request("k1", "ghost", "a", 10), func(err error) bool {
			return errors.Is(err, domain.ErrWalletNotFound)
		}},
		{"system wallet as source", request("k1", "system_usd", "a", 10), func(err error) bool {
			return errors.Is(err, domain.ErrSystemWalletForbidden)
		}},
		{"system wallet as destination", request("k1", "a", "system_usd", 10), func(err error) bool {
			return errors.Is(err, domain.ErrSystemWalletForbidden)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t)
			_, err := e.svc.CreateTransfer(context.Background(), tt.req)
			if !tt.wantErr(err) {
				t.Fatalf("unexpected error: %v", err)
			}
			if n := e.count(t, `SELECT count(*) FROM idempotency_records`); n != 0 {
				t.Fatalf("%d idempotency records stored for a rejected request", n)
			}
			if n := e.count(t, `SELECT count(*) FROM transfers WHERE idempotency_key = 'k1'`); n != 0 {
				t.Fatalf("%d transfers stored for a rejected request", n)
			}
			if e.balance(t, "a") != 1000 {
				t.Fatal("balance changed on a rejected request")
			}
		})
	}
}
