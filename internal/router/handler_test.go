package router_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"testing"

	"wallet-transfer-app/version1/internal/models"
	"wallet-transfer-app/version1/internal/router"
	"wallet-transfer-app/version1/internal/wallet/transaction"

	"github.com/google/uuid"
)

// fakeTransfers returns resp and err, and records the request it was called with.
type fakeTransfers struct {
	resp *models.TransferResponse
	err  error
	got  *models.TransferRequest
}

func (f *fakeTransfers) InitiateTransfer(_ context.Context, req *models.TransferRequest) (*models.TransferResponse, error) {
	f.got = req
	return f.resp, f.err
}

func TestMakeTransfer_MapsServiceErrorsToStatusCodes(t *testing.T) {
	tests := []struct {
		err  error
		want int
	}{
		{transaction.ErrMissingIdempotencyKey, http.StatusBadRequest},
		{transaction.ErrIdempotencyKeyTooLong, http.StatusBadRequest},
		{transaction.ErrInvalidIdempotencyKey, http.StatusBadRequest},
		{transaction.ErrInvalidAmount, http.StatusBadRequest},
		{transaction.ErrAmountTooLarge, http.StatusBadRequest},
		{transaction.ErrSameAccount, http.StatusBadRequest},
		{transaction.ErrCurrencyMismatch, http.StatusBadRequest},
		{transaction.ErrAccountNotFound, http.StatusNotFound},
		{transaction.ErrAccountNotActive, http.StatusUnprocessableEntity},
		{transaction.ErrInsufficientFunds, http.StatusUnprocessableEntity},
		{transaction.ErrBalanceLimitExceeded, http.StatusUnprocessableEntity},
		{transaction.ErrIdempotencyKeyReused, http.StatusUnprocessableEntity},
		{transaction.ErrTransferFailed, http.StatusUnprocessableEntity},
		{fmt.Errorf("lock wallet: %w", transaction.ErrAccountNotFound), http.StatusNotFound},
		{errors.New("connection refused"), http.StatusInternalServerError},
	}
	for _, tc := range tests {
		t.Run(tc.err.Error(), func(t *testing.T) {
			srv := router.NewRouter(&fakeTransfers{err: tc.err})

			rec := post(t, srv, transferBody("k", uuid.New(), uuid.New(), 100))

			if rec.Code != tc.want {
				t.Errorf("status = %d, want %d; body: %s", rec.Code, tc.want, rec.Body)
			}
		})
	}
}

func TestMakeTransfer_HidesUnexpectedErrors(t *testing.T) {
	srv := router.NewRouter(&fakeTransfers{err: errors.New("pq: password authentication failed")})

	rec := post(t, srv, transferBody("k", uuid.New(), uuid.New(), 100))

	if want := `{"error":"internal error"}`; rec.Body.String() != want {
		t.Errorf("body = %s, want %s", rec.Body, want)
	}
}

func TestMakeTransfer_PassesRequestAndReturnsResponse(t *testing.T) {
	source, destination := uuid.New(), uuid.New()
	fake := &fakeTransfers{resp: &models.TransferResponse{
		IdempotencyKey:       "abc123",
		SourceAccountID:      source,
		DestinationAccountID: destination,
		Amount:               100,
		Status:               "PROCESSED",
	}}
	srv := router.NewRouter(fake)

	rec := post(t, srv, transferBody("abc123", source, destination, 100))

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d; body: %s", rec.Code, http.StatusCreated, rec.Body)
	}
	want := models.TransferRequest{IdempotencyKey: "abc123", SourceAccountID: source, DestinationAccountID: destination, Amount: 100}
	if fake.got == nil || *fake.got != want {
		t.Errorf("service got %+v, want %+v", fake.got, want)
	}
	var got models.TransferResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("response is not JSON: %v; body: %s", err, rec.Body)
	}
	if got != *fake.resp {
		t.Errorf("response = %+v, want %+v", got, *fake.resp)
	}
}

func TestMakeTransfer_InvalidBodyNeverReachesService(t *testing.T) {
	fake := &fakeTransfers{}
	srv := router.NewRouter(fake)

	rec := post(t, srv, `{"idempotency_key":`)

	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d; body: %s", rec.Code, http.StatusBadRequest, rec.Body)
	}
	if fake.got != nil {
		t.Errorf("service was called with %+v; an invalid body must be rejected before it", fake.got)
	}
}
