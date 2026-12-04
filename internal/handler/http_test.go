package handler_test

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/vidyadharbusam/wallet-transfer-assignment/internal/handler"
	"github.com/vidyadharbusam/wallet-transfer-assignment/internal/service"
)

func TestTransferRejectsUnknownJSONFields(t *testing.T) {
	api := handler.New(
		service.NewTransferService(nil),
		service.NewWalletService(nil),
		slog.New(slog.NewTextHandler(io.Discard, nil)),
	)
	request := httptest.NewRequest(http.MethodPost, "/transfers", strings.NewReader(`{
		"idempotencyKey":"key",
		"fromWalletId":"a",
		"toWalletId":"b",
		"amount":10,
		"unexpected":true
	}`))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()

	api.ServeHTTP(response, request)

	if response.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusBadRequest)
	}
}

func TestTransferRejectsNonPositiveAmountBeforeDatabase(t *testing.T) {
	api := handler.New(
		service.NewTransferService(nil),
		service.NewWalletService(nil),
		slog.New(slog.NewTextHandler(io.Discard, nil)),
	)
	request := httptest.NewRequest(http.MethodPost, "/transfers", strings.NewReader(`{
		"idempotencyKey":"key",
		"fromWalletId":"a",
		"toWalletId":"b",
		"amount":0
	}`))
	response := httptest.NewRecorder()

	api.ServeHTTP(response, request)

	if response.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusBadRequest)
	}
}
