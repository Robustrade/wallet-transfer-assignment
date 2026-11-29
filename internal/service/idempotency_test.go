package service_test

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/domain"
	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/service"
)

func mustCreate(t *testing.T, svc *service.TransferService, req domain.TransferRequest) service.Result {
	t.Helper()
	res, err := svc.CreateTransfer(context.Background(), req)
	if err != nil {
		t.Fatalf("CreateTransfer(%s): %v", req.IdempotencyKey, err)
	}
	return res
}

func assertReplay(t *testing.T, original, replay service.Result) {
	t.Helper()
	if original.Replayed {
		t.Fatal("the first response must not be marked as a replay")
	}
	if !replay.Replayed {
		t.Fatal("the second response must be marked as a replay")
	}
	if replay.Status != original.Status || !bytes.Equal(replay.Body, original.Body) {
		t.Fatalf("replay differs:\n first: %d %s\nreplay: %d %s", original.Status, original.Body, replay.Status, replay.Body)
	}
}

// The response to the first request is lost; the client retries.
func TestIdempotency_RetryAfterLostResponseReplaysTheOriginal(t *testing.T) {
	e := newEnv(t)
	req := request("k1", "a", "b", 300)
	req.Metadata = map[string]string{"orderId": "ord_1"}

	first := mustCreate(t, e.svc, req)
	second := mustCreate(t, e.svc, req)

	assertReplay(t, first, second)
	if e.balance(t, "a") != 700 || e.balance(t, "b") != 300 {
		t.Fatalf("balances %d/%d: money moved more than once", e.balance(t, "a"), e.balance(t, "b"))
	}
	if n := e.count(t, `SELECT count(*) FROM transfers WHERE idempotency_key = 'k1'`); n != 1 {
		t.Fatalf("%d transfers for one key", n)
	}
}

func TestIdempotency_StoredFailuresReplayEvenAfterTheStateChanges(t *testing.T) {
	t.Run("insufficient funds stays failed after funding", func(t *testing.T) {
		e := newEnv(t)
		req := request("k1", "b", "a", 50) // b is empty
		first := mustCreate(t, e.svc, req)
		if first.Status != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", first.Status)
		}
		e.fund(t, "b", 100)
		assertReplay(t, first, mustCreate(t, e.svc, req))
		if e.balance(t, "b") != 100 {
			t.Fatal("a replayed failure must not move money")
		}
	})
	t.Run("currency mismatch", func(t *testing.T) {
		e := newEnv(t)
		req := request("k1", "a", "eur", 10)
		first := mustCreate(t, e.svc, req)
		assertReplay(t, first, mustCreate(t, e.svc, req))
	})
}

func TestIdempotency_SameKeyDifferentRequestIsRejected(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*domain.TransferRequest)
	}{
		{"different amount", func(r *domain.TransferRequest) { r.Amount = 301 }},
		{"different destination", func(r *domain.TransferRequest) { r.ToWalletID = "eur" }},
		{"different metadata", func(r *domain.TransferRequest) { r.Metadata = map[string]string{"orderId": "ord_2"} }},
		{"currency asserted", func(r *domain.TransferRequest) { r.Currency = "USD" }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t)
			req := request("k1", "a", "b", 300)
			req.Metadata = map[string]string{"orderId": "ord_1"}
			mustCreate(t, e.svc, req)

			changed := req
			tt.mutate(&changed)
			_, err := e.svc.CreateTransfer(context.Background(), changed)
			if !errors.Is(err, domain.ErrIdempotencyKeyReused) {
				t.Fatalf("error = %v, want ErrIdempotencyKeyReused", err)
			}
			if e.balance(t, "a") != 700 {
				t.Fatal("a rejected reuse must not move money")
			}
			// The original outcome is untouched and still replays.
			assertReplayable(t, e, req)
		})
	}
}

func assertReplayable(t *testing.T, e *env, req domain.TransferRequest) {
	t.Helper()
	res, err := e.svc.CreateTransfer(context.Background(), req)
	if err != nil || !res.Replayed {
		t.Fatalf("original request no longer replays: %v (replayed=%v)", err, res.Replayed)
	}
}

func TestIdempotency_EquivalentRequestsReplay(t *testing.T) {
	e := newEnv(t)
	req := request("k1", "a", "b", 10)
	first := mustCreate(t, e.svc, req)

	same := req
	same.Metadata = map[string]string{} // absent and {} mean the same thing
	assertReplay(t, first, mustCreate(t, e.svc, same))
}

// Rejections store nothing, so a corrected request can use the same key.
func TestIdempotency_KeyIsFreeAfterARejection(t *testing.T) {
	tests := []struct {
		name string
		bad  domain.TransferRequest
	}{
		{"after a validation error", request("k1", "a", "b", 0)},
		{"after an unknown wallet", request("k1", "a", "ghost", 10)},
		{"after a SYSTEM wallet", request("k1", "a", "system_usd", 10)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t)
			if _, err := e.svc.CreateTransfer(context.Background(), tt.bad); err == nil {
				t.Fatal("bad request should be rejected")
			}
			res := mustCreate(t, e.svc, request("k1", "a", "b", 10))
			if res.Status != http.StatusCreated || res.Replayed {
				t.Fatalf("corrected request got %d replayed=%v, want a fresh 201", res.Status, res.Replayed)
			}
		})
	}
}
