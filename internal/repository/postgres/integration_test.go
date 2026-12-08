package postgres_test

import (
	"context"
	"errors"
	"testing"

	"github.com/Robustrade/wallet-transfer-assignment/internal/domain"
	"github.com/Robustrade/wallet-transfer-assignment/internal/repository/postgres"
	"github.com/Robustrade/wallet-transfer-assignment/internal/service"
	"github.com/Robustrade/wallet-transfer-assignment/internal/testdb"
)

func TestUnitOfWork_RollbackLeavesNoPartialState(t *testing.T) {
	pool := testdb.Open(t)
	uow := postgres.NewUnitOfWork(pool)
	ctx := context.Background()
	boom := errors.New("boom")

	err := uow.Within(ctx, func(r service.Repositories) error {
		if err := r.Idempotency.Claim(ctx, "rollback-key", "hash"); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("Within err = %v, want boom", err)
	}

	err = uow.Within(ctx, func(r service.Repositories) error {
		_, err := r.Idempotency.Find(ctx, "rollback-key")
		return err
	})
	if !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("Find after rollback: err = %v, want ErrNotFound", err)
	}
}

func TestIdempotencyClaim_DuplicateKeyReturnsErrIdempotencyKeyExists(t *testing.T) {
	pool := testdb.Open(t)
	uow := postgres.NewUnitOfWork(pool)
	ctx := context.Background()

	claim := func(r service.Repositories) error { return r.Idempotency.Claim(ctx, "dup-key", "hash") }
	if err := uow.Within(ctx, claim); err != nil {
		t.Fatalf("first claim: %v", err)
	}
	if err := uow.Within(ctx, claim); !errors.Is(err, domain.ErrIdempotencyKeyExists) {
		t.Fatalf("second claim: err = %v, want ErrIdempotencyKeyExists", err)
	}
}

func TestLockByIDs_OrdersByWalletID(t *testing.T) {
	pool := testdb.Open(t)
	testdb.SeedWallet(t, pool, "b-wallet", 10)
	testdb.SeedWallet(t, pool, "a-wallet", 20)
	uow := postgres.NewUnitOfWork(pool)
	ctx := context.Background()

	err := uow.Within(ctx, func(r service.Repositories) error {
		wallets, err := r.Wallets.LockByIDs(ctx, []string{"b-wallet", "a-wallet"})
		if err != nil {
			return err
		}
		if len(wallets) != 2 || wallets[0].ID != "a-wallet" || wallets[0].Balance != 20 ||
			wallets[1].ID != "b-wallet" || wallets[1].Balance != 10 {
			t.Fatalf("wallets = %+v, want a-wallet(20) then b-wallet(10)", wallets)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("Within: %v", err)
	}
}
