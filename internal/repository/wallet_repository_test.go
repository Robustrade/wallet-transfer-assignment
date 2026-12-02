package repository_test

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"wallet-transfer-service/internal/db"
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

func TestDebitCreditWallet(t *testing.T) {
	ctx := context.Background()
	conn := openTestDB(t)

	if err := repository.CreateWallet(ctx, conn, "w1", 100); err != nil {
		t.Fatalf("create wallet: %v", err)
	}
	if err := repository.CreateWallet(ctx, conn, "w2", 0); err != nil {
		t.Fatalf("create wallet: %v", err)
	}

	if err := repository.DebitWallet(ctx, conn, "w1", 40); err != nil {
		t.Fatalf("debit: %v", err)
	}
	if err := repository.CreditWallet(ctx, conn, "w2", 40); err != nil {
		t.Fatalf("credit: %v", err)
	}

	w1, _ := repository.GetWallet(ctx, conn, "w1")
	w2, _ := repository.GetWallet(ctx, conn, "w2")
	if w1.Balance != 60 {
		t.Errorf("w1 balance = %d, want 60", w1.Balance)
	}
	if w2.Balance != 40 {
		t.Errorf("w2 balance = %d, want 40", w2.Balance)
	}
}

func TestDebitWalletInsufficientFunds(t *testing.T) {
	ctx := context.Background()
	conn := openTestDB(t)
	_ = repository.CreateWallet(ctx, conn, "w1", 10)

	err := repository.DebitWallet(ctx, conn, "w1", 1000)
	if !errors.Is(err, repository.ErrInsufficientFunds) {
		t.Fatalf("err = %v, want ErrInsufficientFunds", err)
	}

	w1, _ := repository.GetWallet(ctx, conn, "w1")
	if w1.Balance != 10 {
		t.Errorf("balance changed after failed debit: got %d, want 10", w1.Balance)
	}
}

func TestDebitWalletNotFound(t *testing.T) {
	ctx := context.Background()
	conn := openTestDB(t)

	err := repository.DebitWallet(ctx, conn, "ghost", 1)
	if !errors.Is(err, repository.ErrWalletNotFound) {
		t.Fatalf("err = %v, want ErrWalletNotFound", err)
	}
}

func TestCreateWallet_DuplicateID(t *testing.T) {
	ctx := context.Background()
	conn := openTestDB(t)

	if err := repository.CreateWallet(ctx, conn, "w1", 10); err != nil {
		t.Fatalf("first create: %v", err)
	}
	err := repository.CreateWallet(ctx, conn, "w1", 20)
	if !errors.Is(err, repository.ErrWalletExists) {
		t.Fatalf("err = %v, want ErrWalletExists", err)
	}
}
