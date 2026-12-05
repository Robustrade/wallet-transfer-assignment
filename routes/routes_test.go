package routes_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"

	"wallet/entity"
	"wallet/routes"
)

type dummy func(context.Context, entity.TransferRequestInput) (entity.TransferMeta, error)

func (d dummy) Create(c context.Context, r entity.TransferRequestInput) (entity.TransferMeta, error) {
	return d(c, r)
}
func TestHTTP(t *testing.T) {
	for _, tc := range []struct {
		name   string
		err    error
		status int
		code   string
	}{
		{"success", nil, 201, "PROCESSED"}, {"insufficient", nil, 422, "INSUFFICIENT_FUNDS"}, {"conflict", entity.ErrKeyConflict, 409, "IDEMPOTENCY_CONFLICT"}, {"missing", entity.ErrWalletMissing, 404, "WALLET_NOT_FOUND"}, {"bad", entity.ErrInvalidRequest, 400, "INVALID_REQUEST"}, {"overflow", entity.ErrBalanceOverflow, 422, "BALANCE_LIMIT"}, {"uncertain", entity.ErrUnavailable, 503, "RETRY_SAME_KEY"}, {"internal", errors.New("private detail"), 500, "INTERNAL_ERROR"}, {"panic", nil, 500, "INTERNAL_ERROR"}, {"malformed", nil, 400, "INVALID_REQUEST"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := routes.New(dummy(func(_ context.Context, r entity.TransferRequestInput) (entity.TransferMeta, error) {
				if tc.name == "panic" {
					panic("private detail")
				}
				if r.Amount != 10 || r.IdempotencyKey != "k" {
					t.Fatal(r)
				}
				m := entity.TransferMeta{TransferId: "t", Status: entity.TransferProcessed}
				if tc.name == "insufficient" {
					m.Status = entity.TransferFailed
					m.FailureCode = entity.InsufficientFunds
				}
				return m, tc.err
			}), slog.New(slog.NewTextHandler(io.Discard, nil)))
			body := `{"fromWalletId":"a","toWalletId":"b","amount":10,"idempotencyKey":"k"}`
			if tc.name == "malformed" {
				body += "{}"
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest("POST", "/transfers", strings.NewReader(body)))
			if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.code) || strings.Contains(w.Body.String(), "private detail") || w.Header().Get("X-Request-ID") == "" {
				t.Fatal(w.Code, w.Body.String())
			}
		})
	}
}
