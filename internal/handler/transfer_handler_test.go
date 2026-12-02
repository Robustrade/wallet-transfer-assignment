package handler_test

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"wallet-transfer-service/internal/db"
	"wallet-transfer-service/internal/handler"
	"wallet-transfer-service/internal/repository"
)

func openTestDB(t *testing.T) *sql.DB {
	t.Helper()
	conn, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func doPost(h http.HandlerFunc, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	rec := httptest.NewRecorder()
	h(rec, req)
	return rec
}

func TestTransferHandler_Success(t *testing.T) {
	conn := openTestDB(t)
	_ = repository.CreateWallet(context.Background(), conn, "w1", 100)
	_ = repository.CreateWallet(context.Background(), conn, "w2", 0)

	h := handler.NewTransferHandler(conn)
	rec := doPost(h, `{"idempotencyKey":"k1","fromWalletId":"w1","toWalletId":"w2","amount":40}`)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201, body = %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"status":"PROCESSED"`) {
		t.Errorf("body missing PROCESSED status: %s", rec.Body.String())
	}
}

func TestTransferHandler_InvalidInput(t *testing.T) {
	conn := openTestDB(t)
	h := handler.NewTransferHandler(conn)

	rec := doPost(h, `{"idempotencyKey":"","fromWalletId":"w1","toWalletId":"w2","amount":10}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
}

func TestTransferHandler_MissingWallet(t *testing.T) {
	conn := openTestDB(t)
	_ = repository.CreateWallet(context.Background(), conn, "w1", 100)
	h := handler.NewTransferHandler(conn)

	rec := doPost(h, `{"idempotencyKey":"k1","fromWalletId":"w1","toWalletId":"ghost","amount":10}`)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

func TestTransferHandler_InsufficientFunds(t *testing.T) {
	conn := openTestDB(t)
	_ = repository.CreateWallet(context.Background(), conn, "w1", 5)
	_ = repository.CreateWallet(context.Background(), conn, "w2", 0)
	h := handler.NewTransferHandler(conn)

	rec := doPost(h, `{"idempotencyKey":"k1","fromWalletId":"w1","toWalletId":"w2","amount":500}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201 (failed transfer is still a created resource), body = %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"status":"FAILED"`) {
		t.Errorf("body missing FAILED status: %s", rec.Body.String())
	}
}

func TestTransferHandler_WrongMethod(t *testing.T) {
	conn := openTestDB(t)
	h := handler.NewTransferHandler(conn)

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	h(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", rec.Code)
	}
}
