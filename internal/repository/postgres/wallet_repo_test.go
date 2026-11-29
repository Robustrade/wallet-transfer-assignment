package postgres_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/domain"
	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/repository/postgres"
	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/testutil/testdb"
)

// createWallets inserts zero-balance USD user wallets.
func createWallets(t *testing.T, store *postgres.Store, ids ...domain.WalletID) {
	t.Helper()
	err := store.WithinTx(context.Background(), func(ctx context.Context, tx *postgres.Tx) error {
		for _, id := range ids {
			if _, err := tx.CreateWallet(ctx, id, domain.WalletKindUser, "USD"); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestCreateWallet_StartsAtZero(t *testing.T) {
	store := postgres.NewStore(testdb.New(t))
	createWallets(t, store, "wallet_1")
	w, err := store.GetWallet(context.Background(), "wallet_1")
	if err != nil {
		t.Fatal(err)
	}
	if w.Balance != 0 || w.Kind != domain.WalletKindUser || w.Currency != "USD" || w.UpdatedAt.IsZero() {
		t.Fatalf("unexpected wallet %+v", w)
	}
}

func TestGetWallet_NotFound(t *testing.T) {
	store := postgres.NewStore(testdb.New(t))
	if _, err := store.GetWallet(context.Background(), "ghost"); !errors.Is(err, domain.ErrWalletNotFound) {
		t.Fatalf("error = %v, want ErrWalletNotFound", err)
	}
}

func TestLockWalletsForTransfer_ReturnsFromAndToInRequestOrder(t *testing.T) {
	store := postgres.NewStore(testdb.New(t))
	createWallets(t, store, "a", "z")
	for _, pair := range [][2]domain.WalletID{{"a", "z"}, {"z", "a"}} {
		err := store.WithinTx(context.Background(), func(ctx context.Context, tx *postgres.Tx) error {
			from, to, err := tx.LockWalletsForTransfer(ctx, pair[0], pair[1])
			if err != nil {
				return err
			}
			if from.ID != pair[0] || to.ID != pair[1] {
				t.Errorf("lock(%s, %s) returned (%s, %s)", pair[0], pair[1], from.ID, to.ID)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestLockWalletsForTransfer_Errors(t *testing.T) {
	store := postgres.NewStore(testdb.New(t))
	createWallets(t, store, "a")
	tests := []struct {
		name     string
		from, to domain.WalletID
		want     error
	}{
		{"missing destination", "a", "ghost", domain.ErrWalletNotFound},
		{"missing source", "ghost", "a", domain.ErrWalletNotFound},
		{"same wallet", "a", "a", domain.ErrSameWallet},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := store.WithinTx(context.Background(), func(ctx context.Context, tx *postgres.Tx) error {
				_, _, err := tx.LockWalletsForTransfer(ctx, tt.from, tt.to)
				return err
			})
			if !errors.Is(err, tt.want) {
				t.Fatalf("error = %v, want %v", err, tt.want)
			}
		})
	}
}

// holdLock locks wallet "a" in its own open transaction until the test ends.
func holdLock(t *testing.T, db *pgxpool.Pool, clause string) {
	t.Helper()
	ctx := context.Background()
	holder, err := db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = holder.Rollback(ctx) })
	if _, err := holder.Exec(ctx, `SELECT 1 FROM wallets WHERE id = 'a' `+clause); err != nil {
		t.Fatal(err)
	}
}

func TestLockWalletsForTransfer_BlocksASecondLocker(t *testing.T) {
	db := testdb.New(t, testdb.WithRuntimeParam("lock_timeout", "200ms"))
	store := postgres.NewStore(db)
	createWallets(t, store, "a", "b")
	holdLock(t, db, "FOR NO KEY UPDATE")

	err := store.WithinTx(context.Background(), func(ctx context.Context, tx *postgres.Tx) error {
		_, _, err := tx.LockWalletsForTransfer(ctx, "b", "a")
		return err
	})
	if !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("error = %v, want the second locker to time out (ErrUnavailable)", err)
	}
}

// The hidden-lock finding from 00-research §4.1, at the repository level:
// a foreign-key insert takes FOR KEY SHARE on the referenced wallet. That
// is compatible with our FOR NO KEY UPDATE, but blocked by FOR UPDATE.
func TestFKInsert_IsNotBlockedByNoKeyUpdateButIsByForUpdate(t *testing.T) {
	insertReferencingRow := func(ctx context.Context, tx *postgres.Tx) error {
		// The status is never committed: this transaction always rolls back.
		if err := tx.Exec(ctx, `INSERT INTO transfers (idempotency_key, from_wallet_id, to_wallet_id, amount, currency)
		                        VALUES ('k', 'a', 'b', 1, 'USD')`); err != nil {
			return err
		}
		return errRollback
	}
	tests := []struct {
		lockClause  string
		wantBlocked bool
	}{
		{"FOR NO KEY UPDATE", false},
		{"FOR UPDATE", true},
	}
	for _, tt := range tests {
		t.Run(tt.lockClause, func(t *testing.T) {
			db := testdb.New(t, testdb.WithRuntimeParam("lock_timeout", "200ms"))
			store := postgres.NewStore(db)
			createWallets(t, store, "a", "b")
			holdLock(t, db, tt.lockClause)

			start := time.Now()
			err := store.WithinTx(context.Background(), insertReferencingRow)
			blocked := errors.Is(err, domain.ErrUnavailable)
			if !blocked && !errors.Is(err, errRollback) {
				t.Fatalf("unexpected error: %v", err)
			}
			if blocked != tt.wantBlocked {
				t.Fatalf("FK insert blocked = %v (after %v), want %v", blocked, time.Since(start), tt.wantBlocked)
			}
			if blocked {
				var pgErr *pgconn.PgError
				if !errors.As(err, &pgErr) || pgErr.Code != "55P03" {
					t.Fatalf("expected lock_timeout (55P03), got %v", err)
				}
			}
		})
	}
}

var errRollback = errors.New("rollback on purpose")

func TestApplyBalanceChanges(t *testing.T) {
	store := postgres.NewStore(testdb.New(t))
	createWallets(t, store, "a", "b")
	ctx := context.Background()

	before := time.Now().Add(-time.Second)
	err := store.WithinTx(ctx, func(ctx context.Context, tx *postgres.Tx) error {
		_, to, err := tx.LockWalletsForTransfer(ctx, "a", "b")
		if err != nil {
			return err
		}
		to.Balance += 40
		if err := tx.ApplyBalanceChanges(ctx, postgres.BalanceChange{Wallet: to, Delta: 40}); err != nil {
			return err
		}
		if !to.UpdatedAt.After(before) {
			t.Errorf("updated_at not refreshed: %v", to.UpdatedAt)
		}
		if err := tx.Exec(ctx, `DO $$ BEGIN
		        IF (SELECT balance FROM wallets WHERE id = 'b') <> 40 THEN RAISE EXCEPTION 'balance not applied'; END IF;
		    END $$`); err != nil {
			return err
		}
		return errRollback // the balance has no ledger entries, so never commit it
	})
	if !errors.Is(err, errRollback) {
		t.Fatal(err)
	}
}

func TestApplyBalanceChanges_DetectsDrift(t *testing.T) {
	store := postgres.NewStore(testdb.New(t))
	createWallets(t, store, "a", "b")
	err := store.WithinTx(context.Background(), func(ctx context.Context, tx *postgres.Tx) error {
		_, to, err := tx.LockWalletsForTransfer(ctx, "a", "b")
		if err != nil {
			return err
		}
		// Someone else's write that the in-memory copy did not see.
		if err := tx.Exec(ctx, `UPDATE wallets SET balance = 5 WHERE id = 'b'`); err != nil {
			return err
		}
		to.Balance += 10
		return tx.ApplyBalanceChanges(ctx, postgres.BalanceChange{Wallet: to, Delta: 10})
	})
	if !errors.Is(err, postgres.ErrBalanceDrift) {
		t.Fatalf("error = %v, want ErrBalanceDrift", err)
	}
}

func TestApplyBalanceChanges_DatabaseRejectsNegativeUserBalance(t *testing.T) {
	store := postgres.NewStore(testdb.New(t))
	createWallets(t, store, "a", "b")
	err := store.WithinTx(context.Background(), func(ctx context.Context, tx *postgres.Tx) error {
		from, _, err := tx.LockWalletsForTransfer(ctx, "a", "b")
		if err != nil {
			return err
		}
		from.Balance -= 1 // bypasses the domain rule on purpose
		return tx.ApplyBalanceChanges(ctx, postgres.BalanceChange{Wallet: from, Delta: -1})
	})
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.ConstraintName != "wallets_balance_non_negative" {
		t.Fatalf("error = %v, want the balance CHECK to fire", err)
	}
}
