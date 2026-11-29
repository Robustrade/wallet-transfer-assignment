package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/shailendra3223/wallet-transfer-assignment/internal/domain"
	"github.com/shailendra3223/wallet-transfer-assignment/internal/service"
)

type transferCreatorFunc func(context.Context, domain.TransferRequest) (service.Result, error)

func (f transferCreatorFunc) CreateTransfer(ctx context.Context, request domain.TransferRequest) (service.Result, error) {
	return f(ctx, request)
}

func TestTransferHandlerForwardsServiceStatusAndBodyBytes(t *testing.T) {
	const responseBody = "{ \"status\" : \"PROCESSED\" }\n"
	called := false
	handler := NewTransferHandler(transferCreatorFunc(func(_ context.Context, request domain.TransferRequest) (service.Result, error) {
		called = true
		if request.IdempotencyKey != "transfer-001" {
			t.Errorf("idempotency key = %q, want transfer-001", request.IdempotencyKey)
		}
		return service.Result{StatusCode: http.StatusCreated, Body: []byte(responseBody)}, nil
	}), slog.New(slog.NewTextHandler(io.Discard, nil)))

	response := serveTransferRequest(handler, `{"idempotencyKey":"transfer-001","fromWalletId":"wallet-a","toWalletId":"wallet-b","amount":100}`)
	if !called {
		t.Fatal("transfer service was not called")
	}
	if response.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusCreated)
	}
	if got := response.Body.String(); got != responseBody {
		t.Fatalf("response body = %q, want exact bytes %q", got, responseBody)
	}
	assertJSONContentType(t, response)
}

func TestTransferHandlerEnforcesMethod(t *testing.T) {
	called := false
	handler := NewTransferHandler(transferCreatorFunc(func(context.Context, domain.TransferRequest) (service.Result, error) {
		called = true
		return service.Result{}, nil
	}), nil)
	request := httptest.NewRequest(http.MethodGet, "/transfers", nil)
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)
	if response.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusMethodNotAllowed)
	}
	if got := response.Header().Get("Allow"); got != http.MethodPost {
		t.Errorf("Allow = %q, want POST", got)
	}
	if called {
		t.Error("transfer service was called for a non-POST request")
	}
	assertJSONContentType(t, response)
}

func TestTransferHandlerRejectsMalformedJSON(t *testing.T) {
	assertTransportRequestRejected(t, `{"idempotencyKey":`, http.StatusBadRequest)
}

func TestTransferHandlerRequiresUsableIdempotencyKey(t *testing.T) {
	for _, body := range []string{
		`{"fromWalletId":"wallet-a","toWalletId":"wallet-b","amount":1}`,
		`{"idempotencyKey":"  ","fromWalletId":"wallet-a","toWalletId":"wallet-b","amount":1}`,
	} {
		assertTransportRequestRejected(t, body, http.StatusBadRequest)
	}
}

func TestTransferHandlerValidatesIdempotencyKeyBeforeServiceCall(t *testing.T) {
	validKey := strings.Repeat("a", domain.MaxIdempotencyKeyBytes)
	for _, key := range []string{
		strings.Repeat("a", domain.MaxIdempotencyKeyBytes+1),
		strings.Repeat("é", 128),
		`key\u0000with-nul`,
	} {
		assertTransportRequestRejected(t,
			`{"idempotencyKey":"`+key+`","fromWalletId":"a","toWalletId":"b","amount":1}`,
			http.StatusBadRequest,
		)
	}

	called := false
	handler := NewTransferHandler(transferCreatorFunc(func(context.Context, domain.TransferRequest) (service.Result, error) {
		called = true
		return service.Result{StatusCode: http.StatusCreated, Body: []byte(`{}`)}, nil
	}), nil)
	response := serveTransferRequest(handler,
		`{"idempotencyKey":"`+validKey+`","fromWalletId":"a","toWalletId":"b","amount":1}`)
	if !called || response.Code != http.StatusCreated {
		t.Fatalf("service called = %t, status = %d; want true and 201 for the 255-byte boundary", called, response.Code)
	}
}

func TestTransferHandlerRejectsOversizedRequestBody(t *testing.T) {
	body := `{"idempotencyKey":"large","extra":"` + strings.Repeat("x", maxTransferRequestBytes) + `"}`
	assertTransportRequestRejected(t, body, http.StatusRequestEntityTooLarge)
}

func TestTransferHandlerRejectsMultipleJSONDocuments(t *testing.T) {
	assertTransportRequestRejected(t,
		`{"idempotencyKey":"first","fromWalletId":"a","toWalletId":"b","amount":1} {}`,
		http.StatusBadRequest,
	)
}

func TestTransferHandlerForwardsTerminalBusinessFailure(t *testing.T) {
	const responseBody = `{"transferId":"transfer-1","status":"FAILED","error":{"code":"INSUFFICIENT_FUNDS","message":"Insufficient wallet balance"}}`
	handler := NewTransferHandler(transferCreatorFunc(func(context.Context, domain.TransferRequest) (service.Result, error) {
		return service.Result{StatusCode: http.StatusUnprocessableEntity, Body: []byte(responseBody)}, nil
	}), nil)

	response := serveTransferRequest(handler, `{"idempotencyKey":"failure","fromWalletId":"wallet-a","toWalletId":"wallet-b","amount":100}`)
	if response.Code != http.StatusUnprocessableEntity || response.Body.String() != responseBody {
		t.Fatalf("response = (%d, %q), want exact 422 body %q", response.Code, response.Body.String(), responseBody)
	}
	assertJSONContentType(t, response)
}

func TestTransferHandlerHidesInfrastructureErrorsAndSuggestsSafeRetry(t *testing.T) {
	const sensitiveError = "password=do-not-return SELECT private_table"
	handler := NewTransferHandler(transferCreatorFunc(func(context.Context, domain.TransferRequest) (service.Result, error) {
		return service.Result{}, errors.New(sensitiveError)
	}), slog.New(slog.NewTextHandler(io.Discard, nil)))

	response := serveTransferRequest(handler, `{"idempotencyKey":"retry-me","fromWalletId":"wallet-a","toWalletId":"wallet-b","amount":1}`)
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusServiceUnavailable)
	}
	if strings.Contains(response.Body.String(), sensitiveError) || strings.Contains(response.Body.String(), "do-not-return") {
		t.Fatalf("response leaked internal error: %q", response.Body.String())
	}
	if !strings.Contains(response.Body.String(), "same idempotency key") {
		t.Fatalf("response does not advise safe retry: %q", response.Body.String())
	}
	assertJSONContentType(t, response)
}

func TestTransferHandlerDelegatesChangedDetailsWithUsableKey(t *testing.T) {
	called := false
	handler := NewTransferHandler(transferCreatorFunc(func(_ context.Context, request domain.TransferRequest) (service.Result, error) {
		called = true
		if request.IdempotencyKey != "existing-key" || request.FromWalletID != request.ToWalletID || request.Amount != -1 {
			t.Errorf("service received request %+v, want the changed details unchanged", request)
		}
		return service.Result{StatusCode: http.StatusCreated, Body: []byte(`{"status":"PROCESSED"}`), Replayed: true}, nil
	}), nil)

	response := serveTransferRequest(handler, `{"idempotencyKey":"existing-key","fromWalletId":"same","toWalletId":"same","amount":-1}`)
	if !called {
		t.Fatal("service was not given the request to resolve the existing idempotency key")
	}
	if response.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusCreated)
	}
}

func TestTransferHandlerAcceptsUnknownFieldsForReplayCompatibility(t *testing.T) {
	called := false
	handler := NewTransferHandler(transferCreatorFunc(func(_ context.Context, request domain.TransferRequest) (service.Result, error) {
		called = true
		if request.IdempotencyKey != "existing-key" {
			t.Errorf("idempotency key = %q, want existing-key", request.IdempotencyKey)
		}
		return service.Result{StatusCode: http.StatusCreated, Body: []byte(`{}`)}, nil
	}), nil)

	response := serveTransferRequest(handler, `{"idempotencyKey":"existing-key","extra":"future-field"}`)
	if !called || response.Code != http.StatusCreated {
		t.Fatalf("service called = %t, status = %d; want true and 201", called, response.Code)
	}
}

func TestTransferHandlerRejectsAmountsOutsideInt64(t *testing.T) {
	assertTransportRequestRejected(t,
		`{"idempotencyKey":"too-large","fromWalletId":"a","toWalletId":"b","amount":9223372036854775808}`,
		http.StatusBadRequest,
	)
}

func assertTransportRequestRejected(t *testing.T, body string, wantStatus int) {
	t.Helper()
	called := false
	handler := NewTransferHandler(transferCreatorFunc(func(context.Context, domain.TransferRequest) (service.Result, error) {
		called = true
		return service.Result{}, nil
	}), nil)

	response := serveTransferRequest(handler, body)
	if response.Code != wantStatus {
		t.Fatalf("status = %d, want %d; body=%s", response.Code, wantStatus, response.Body)
	}
	if called {
		t.Error("transfer service was called for a malformed transport request")
	}
	assertJSONContentType(t, response)
	var parsed errorResponse
	if err := json.Unmarshal(response.Body.Bytes(), &parsed); err != nil {
		t.Fatalf("error response is not JSON: %v", err)
	}
	if parsed.Error.Code == "" || parsed.Error.Message == "" {
		t.Fatalf("error response is missing code or message: %+v", parsed)
	}
}

func serveTransferRequest(handler http.Handler, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost, "/transfers", bytes.NewBufferString(body))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func assertJSONContentType(t *testing.T, response *httptest.ResponseRecorder) {
	t.Helper()
	if got := response.Header().Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", got)
	}
}
