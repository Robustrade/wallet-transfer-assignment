package postgres_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/domain"
	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/repository/postgres"
	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/testutil/invariants"
	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/testutil/testdb"
)

// postTransfer runs the repository calls in the order the service will:
// lock, insert PENDING, apply the domain rule, write balances and legs,
// finish. It returns the stored transfer.
func postTransfer(t *testing.T, store *postgres.Store, key string, from, to domain.WalletID, amount domain.Amount) *domain.Transfer {
	t.Helper()
	var tr *domain.Transfer
	err := store.WithinTx(context.Background(), func(ctx context.Context, tx *postgres.Tx) error {
		src, dst, err := tx.LockWalletsForTransfer(ctx, from, to)
		if err != nil {
			return err
		}
		tr = domain.NewPendingTransfer(key, from, to, amount, src.Currency, map[string]string{"source": "test"})
		if err := tx.InsertTransfer(ctx, tr); err != nil {
			return err
		}
		entries, err := domain.Post(tr, src, dst)
		if err == nil {
			if err := tx.ApplyBalanceChanges(ctx,
				postgres.BalanceChange{Wallet: src, Delta: -amount.Int64()},
				postgres.BalanceChange{Wallet: dst, Delta: amount.Int64()}); err != nil {
				return err
			}
			if err := tx.InsertLedgerEntries(ctx, entries); err != nil {
				return err
			}
		} else if !errors.Is(err, domain.ErrInsufficientFunds) {
			return err
		}
		return tx.FinishTransfer(ctx, tr)
	})
	if err != nil {
		t.Fatalf("post transfer %s: %v", key, err)
	}
	return tr
}

func setupFunded(t *testing.T) *postgres.Store {
	t.Helper()
	db := testdb.New(t)
	store := postgres.NewStore(db)
	err := store.WithinTx(context.Background(), func(ctx context.Context, tx *postgres.Tx) error {
		if _, err := tx.CreateWallet(ctx, "system_usd", domain.WalletKindSystem, "USD"); err != nil {
			return err
		}
		for _, id := range []domain.WalletID{"a", "b"} {
			if _, err := tx.CreateWallet(ctx, id, domain.WalletKindUser, "USD"); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	postTransfer(t, store, "fund-a", "system_usd", "a", 1000)
	t.Cleanup(func() { invariants.Assert(t, db) })
	return store
}

func TestPostTransfer_ProcessedRoundTrip(t *testing.T) {
	store := setupFunded(t)
	tr := postTransfer(t, store, "k1", "a", "b", 300)

	got, err := store.GetTransfer(context.Background(), tr.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != domain.StatusProcessed || got.Amount != 300 || got.FailureReason != "" {
		t.Fatalf("unexpected transfer %+v", got)
	}
	if !reflect.DeepEqual(got.Metadata, map[string]string{"source": "test"}) {
		t.Fatalf("metadata = %v", got.Metadata)
	}
	if got.CreatedAt.IsZero() || got.UpdatedAt.Before(got.CreatedAt) {
		t.Fatalf("timestamps not set: %v / %v", got.CreatedAt, got.UpdatedAt)
	}
	a, _ := store.GetWallet(context.Background(), "a")
	b, _ := store.GetWallet(context.Background(), "b")
	if a.Balance != 700 || b.Balance != 300 {
		t.Fatalf("balances = %d/%d, want 700/300", a.Balance, b.Balance)
	}
}

func TestPostTransfer_InsufficientFundsIsStoredAsFailed(t *testing.T) {
	store := setupFunded(t)
	tr := postTransfer(t, store, "k1", "b", "a", 1) // b has nothing

	got, err := store.GetTransfer(context.Background(), tr.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != domain.StatusFailed || got.FailureReason != domain.FailureInsufficientFunds {
		t.Fatalf("transfer = %s/%q, want FAILED/insufficient_funds", got.Status, got.FailureReason)
	}
}

func TestFinishTransfer_OnlyOnce(t *testing.T) {
	store := setupFunded(t)
	tr := postTransfer(t, store, "k1", "a", "b", 10)

	err := store.WithinTx(context.Background(), func(ctx context.Context, tx *postgres.Tx) error {
		again := *tr
		again.Status = domain.StatusFailed
		again.FailureReason = domain.FailureInsufficientFunds
		return tx.FinishTransfer(ctx, &again)
	})
	if !errors.Is(err, domain.ErrInvalidTransition) {
		t.Fatalf("error = %v, want ErrInvalidTransition", err)
	}
}

func TestInsertLedgerEntries_FillsIDs(t *testing.T) {
	store := setupFunded(t)
	var entries []domain.LedgerEntry
	err := store.WithinTx(context.Background(), func(ctx context.Context, tx *postgres.Tx) error {
		src, dst, err := tx.LockWalletsForTransfer(ctx, "a", "b")
		if err != nil {
			return err
		}
		tr := domain.NewPendingTransfer("k1", "a", "b", 5, "USD", nil)
		if err := tx.InsertTransfer(ctx, tr); err != nil {
			return err
		}
		if entries, err = domain.Post(tr, src, dst); err != nil {
			return err
		}
		if err := tx.ApplyBalanceChanges(ctx,
			postgres.BalanceChange{Wallet: src, Delta: -5}, postgres.BalanceChange{Wallet: dst, Delta: 5}); err != nil {
			return err
		}
		if err := tx.InsertLedgerEntries(ctx, entries); err != nil {
			return err
		}
		return tx.FinishTransfer(ctx, tr)
	})
	if err != nil {
		t.Fatal(err)
	}
	if entries[0].ID == 0 || entries[1].ID == 0 || entries[0].ID == entries[1].ID || entries[0].CreatedAt.IsZero() {
		t.Fatalf("ids/timestamps not filled: %+v", entries)
	}
}

func TestGetTransfer_NotFound(t *testing.T) {
	store := postgres.NewStore(testdb.New(t))
	for _, id := range []string{"00000000-0000-0000-0000-000000000000", "not-a-uuid", ""} {
		if _, err := store.GetTransfer(context.Background(), id); !errors.Is(err, domain.ErrTransferNotFound) {
			t.Errorf("GetTransfer(%q) error = %v, want ErrTransferNotFound", id, err)
		}
	}
}
