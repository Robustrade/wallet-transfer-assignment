package handler

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Robustrade/wallet-transfer-assignment/internal/domain"
	"github.com/Robustrade/wallet-transfer-assignment/internal/service"
)

type fakeCreator struct {
	result service.Result
	err    error
	calls  int
}

func (f *fakeCreator) CreateTransfer(_ context.Context, _ service.CreateTransferCommand) (service.Result, error) {
	f.calls++
	return f.result, f.err
}

const validBody = `{"idempotencyKey":"abc123","fromWalletId":"wallet_1","toWalletId":"wallet_2","amount":100}`

func TestCreateTransfer_MapsServiceOutcomeToHTTP(t *testing.T) {
	tests := []struct {
		name       string
		body       string
		result     service.Result
		err        error
		wantStatus int
		wantCalled bool
	}{
		{
			name:       "processed is returned as 201 with stored body",
			body:       validBody,
			result:     service.Result{StatusCode: http.StatusCreated, Body: []byte(`{"status":"PROCESSED"}`)},
			wantStatus: http.StatusCreated,
			wantCalled: true,
		},
		{
			name:       "insufficient funds is replayed as 402",
			body:       validBody,
			result:     service.Result{StatusCode: http.StatusPaymentRequired, Body: []byte(`{"status":"FAILED"}`)},
			wantStatus: http.StatusPaymentRequired,
			wantCalled: true,
		},
		{
			name:       "invalid input maps to 400",
			body:       validBody,
			err:        fmt.Errorf("%w: amount must be positive", domain.ErrInvalidInput),
			wantStatus: http.StatusBadRequest,
			wantCalled: true,
		},
		{
			name:       "unknown wallet maps to 404",
			body:       validBody,
			err:        domain.ErrWalletNotFound,
			wantStatus: http.StatusNotFound,
			wantCalled: true,
		},
		{
			name:       "key reused with different body maps to 422",
			body:       validBody,
			err:        domain.ErrIdempotencyConflict,
			wantStatus: http.StatusUnprocessableEntity,
			wantCalled: true,
		},
		{
			name:       "unexpected error maps to 500",
			body:       validBody,
			err:        errors.New("connection refused"),
			wantStatus: http.StatusInternalServerError,
			wantCalled: true,
		},
		{
			name:       "malformed JSON returns 400 without calling the service",
			body:       `{"idempotencyKey":`,
			wantStatus: http.StatusBadRequest,
			wantCalled: false,
		},
		{
			name:       "missing idempotency key is rejected by the service as 400",
			body:       `{"fromWalletId":"wallet_1","toWalletId":"wallet_2","amount":100}`,
			err:        fmt.Errorf("%w: idempotencyKey is required", domain.ErrInvalidInput),
			wantStatus: http.StatusBadRequest,
			wantCalled: true,
		},
		{
			name:       "unknown field returns 400 without calling the service",
			body:       `{"idempotencyKey":"k","fromWalletId":"a","toWalletId":"b","amount":1,"extra":true}`,
			wantStatus: http.StatusBadRequest,
			wantCalled: false,
		},
		{
			name:       "trailing whitespace after the object is accepted",
			body:       validBody + " \n\t ",
			result:     service.Result{StatusCode: http.StatusCreated, Body: []byte(`{"status":"PROCESSED"}`)},
			wantStatus: http.StatusCreated,
			wantCalled: true,
		},
		{
			name:       "second JSON value after a valid transfer returns 400 without calling the service",
			body:       validBody + validBody,
			result:     service.Result{StatusCode: http.StatusCreated, Body: []byte(`{"status":"PROCESSED"}`)},
			wantStatus: http.StatusBadRequest,
			wantCalled: false,
		},
		{
			name:       "trailing scalar after a valid transfer returns 400 without calling the service",
			body:       validBody + ` 42`,
			result:     service.Result{StatusCode: http.StatusCreated, Body: []byte(`{"status":"PROCESSED"}`)},
			wantStatus: http.StatusBadRequest,
			wantCalled: false,
		},
		{
			name:       "trailing garbage after a valid transfer returns 400 without calling the service",
			body:       validBody + ` xyz`,
			result:     service.Result{StatusCode: http.StatusCreated, Body: []byte(`{"status":"PROCESSED"}`)},
			wantStatus: http.StatusBadRequest,
			wantCalled: false,
		},
		{
			name:       "oversized trailing data after a valid transfer returns 400 without calling the service",
			body:       validBody + strings.Repeat(" ", maxBodyBytes),
			result:     service.Result{StatusCode: http.StatusCreated, Body: []byte(`{"status":"PROCESSED"}`)},
			wantStatus: http.StatusBadRequest,
			wantCalled: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := &fakeCreator{result: tt.result, err: tt.err}
			router := NewRouter(NewTransferHandler(svc))

			req := httptest.NewRequest(http.MethodPost, "/transfers", strings.NewReader(tt.body))
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)

			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d (body: %s)", rec.Code, tt.wantStatus, rec.Body.String())
			}
			if called := svc.calls > 0; called != tt.wantCalled {
				t.Fatalf("service called = %v, want %v", called, tt.wantCalled)
			}
			if tt.err == nil && tt.wantCalled && rec.Body.String() != string(tt.result.Body) {
				t.Fatalf("body = %q, want stored body %q", rec.Body.String(), tt.result.Body)
			}
		})
	}
}
