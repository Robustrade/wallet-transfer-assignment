package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"

	"wallet-transfer-service/internal/database"
	"wallet-transfer-service/internal/domain"
	"wallet-transfer-service/internal/handler"
	"wallet-transfer-service/internal/repository"
	"wallet-transfer-service/internal/service"

	"github.com/gin-gonic/gin"
)

func setupRouter(t *testing.T) *gin.Engine {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set TEST_DATABASE_URL to run PostgreSQL integration tests")
	}
	pool, err := database.NewPostgresPool(dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)

	store := repository.NewPostgresStore(pool)
	svc := service.NewTransferService(store)
	h := handler.NewTransferHandler(svc)
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.POST("/transfers", h.CreateTransfer)
	return r
}

func postTransfer(r http.Handler, req domain.CreateTransferRequest) (int, domain.TransferResponse) {
	body, _ := json.Marshal(req)
	rec := httptest.NewRecorder()
	httpReq := httptest.NewRequest(http.MethodPost, "/transfers", bytes.NewReader(body))
	httpReq.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(rec, httpReq)

	var response domain.TransferResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &response)
	return rec.Code, response
}

func TestTransferAndIdempotency(t *testing.T) {
	r := setupRouter(t)
	key := fmt.Sprintf("test-idem-%d", os.Getpid())
	req := domain.CreateTransferRequest{IdempotencyKey: key, FromWalletID: "wallet_1", ToWalletID: "wallet_2", Amount: 100}

	status1, first := postTransfer(r, req)
	status2, second := postTransfer(r, req)
	if status1 != http.StatusCreated || status2 != status1 {
		t.Fatalf("expected 201 twice, got %d and %d", status1, status2)
	}
	if first.TransferID != second.TransferID {
		t.Fatalf("retry created a different transfer: %d vs %d", first.TransferID, second.TransferID)
	}
	if first.Status != "PROCESSED" {
		t.Fatalf("expected PROCESSED, got %s", first.Status)
	}
}

func TestConcurrentTransfersDoNotOverspend(t *testing.T) {
	r := setupRouter(t)
	// Use a dedicated test wallet; create/reset it before running this test.
	dsn := os.Getenv("TEST_DATABASE_URL")
	pool, err := database.NewPostgresPool(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	const walletID = "concurrency_test_wallet"
	_, err = pool.Exec(context.Background(), `
		INSERT INTO wallets(wallet_id, balance) VALUES($1, 1000)
		ON CONFLICT(wallet_id) DO UPDATE SET balance = 1000
	`, walletID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = pool.Exec(context.Background(), `
		INSERT INTO wallets(wallet_id, balance) VALUES('concurrency_sink_wallet', 0)
		ON CONFLICT(wallet_id) DO NOTHING
	`)
	if err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	statuses := make(chan int, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			req := domain.CreateTransferRequest{
				IdempotencyKey: fmt.Sprintf("concurrency-%d-%d", os.Getpid(), i),
				FromWalletID:   walletID, ToWalletID: "concurrency_sink_wallet", Amount: 700,
			}
			status, _ := postTransfer(r, req)
			statuses <- status
		}(i)
	}
	wg.Wait()
	close(statuses)

	successes := 0
	for status := range statuses {
		if status == http.StatusCreated {
			successes++
		}
	}
	if successes != 1 {
		t.Fatalf("expected exactly one successful transfer, got %d", successes)
	}
	var balance int64
	if err := pool.QueryRow(context.Background(), `SELECT balance FROM wallets WHERE wallet_id=$1`, walletID).Scan(&balance); err != nil {
		t.Fatal(err)
	}
	if balance != 300 {
		t.Fatalf("expected remaining balance 300, got %d", balance)
	}
}
