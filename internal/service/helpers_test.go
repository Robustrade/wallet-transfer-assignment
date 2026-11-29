package service_test

import (
	"context"
	"encoding/json"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/api"
	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/domain"
	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/repository/postgres"
	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/service"
	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/testutil/invariants"
	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/testutil/testdb"
)

type env struct {
	db    *pgxpool.Pool
	store *postgres.Store
	svc   *service.TransferService
}

// newEnv creates USD wallets "a" (funded with 1000) and "b" (empty), a EUR
// wallet "eur", and one SYSTEM wallet per currency. Ledger invariants are
// checked when the test ends.
func newEnv(t *testing.T, opts ...testdb.Option) *env {
	t.Helper()
	db := testdb.New(t, opts...)
	store := postgres.NewStore(db)
	e := &env{db: db, store: store, svc: service.NewTransferService(postgres.ServiceStore{Store: store})}

	err := store.WithinTx(context.Background(), func(ctx context.Context, tx *postgres.Tx) error {
		wallets := []struct {
			id       domain.WalletID
			kind     domain.WalletKind
			currency domain.Currency
		}{
			{"system_usd", domain.WalletKindSystem, "USD"},
			{"system_eur", domain.WalletKindSystem, "EUR"},
			{"a", domain.WalletKindUser, "USD"},
			{"b", domain.WalletKindUser, "USD"},
			{"eur", domain.WalletKindUser, "EUR"},
		}
		for _, w := range wallets {
			if _, err := tx.CreateWallet(ctx, w.id, w.kind, w.currency); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	e.fund(t, "a", 1000)
	t.Cleanup(func() { invariants.Assert(t, db) })
	return e
}

// fund moves money from the SYSTEM wallet with repository calls, so tests
// of the service do not depend on the service's own funding path.
func (e *env) fund(t *testing.T, to domain.WalletID, amount domain.Amount) {
	t.Helper()
	err := e.store.WithinTx(context.Background(), func(ctx context.Context, tx *postgres.Tx) error {
		sys, dst, err := tx.LockWalletsForTransfer(ctx, "system_usd", to)
		if err != nil {
			return err
		}
		tr := domain.NewPendingTransfer("fund-"+string(to)+"-"+t.Name(), sys.ID, dst.ID, amount, "USD", nil)
		if err := tx.InsertTransfer(ctx, tr); err != nil {
			return err
		}
		entries, err := domain.Post(tr, sys, dst)
		if err != nil {
			return err
		}
		if err := tx.ApplyBalanceChanges(ctx,
			domain.BalanceChange{Wallet: sys, Delta: -amount.Int64()},
			domain.BalanceChange{Wallet: dst, Delta: amount.Int64()}); err != nil {
			return err
		}
		if err := tx.InsertLedgerEntries(ctx, entries); err != nil {
			return err
		}
		return tx.FinishTransfer(ctx, tr)
	})
	if err != nil {
		t.Fatalf("fund %s: %v", to, err)
	}
}

func (e *env) balance(t *testing.T, id domain.WalletID) int64 {
	t.Helper()
	w, err := e.store.GetWallet(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return w.Balance
}

func (e *env) count(t *testing.T, query string, args ...any) int {
	t.Helper()
	var n int
	if err := e.db.QueryRow(context.Background(), query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func request(key string, from, to domain.WalletID, amount int64) domain.TransferRequest {
	return domain.TransferRequest{IdempotencyKey: key, FromWalletID: from, ToWalletID: to, Amount: amount}
}

func decodeTransfer(t *testing.T, body []byte) api.Transfer {
	t.Helper()
	var tr api.Transfer
	if err := json.Unmarshal(body, &tr); err != nil {
		t.Fatalf("decode transfer %s: %v", body, err)
	}
	return tr
}

func decodeProblem(t *testing.T, body []byte) api.Problem {
	t.Helper()
	var p api.Problem
	if err := json.Unmarshal(body, &p); err != nil {
		t.Fatalf("decode problem %s: %v", body, err)
	}
	return p
}

// releaser returns a func that closes release once. It is also registered
// as a cleanup, which runs before the test database's own cleanup: if the
// test fails while a transfer is paused on release, the transfer is let go
// and returns its connection, instead of making pool.Close wait forever.
func releaser(t *testing.T, release chan struct{}) func() {
	t.Helper()
	f := sync.OnceFunc(func() { close(release) })
	t.Cleanup(f)
	return f
}
