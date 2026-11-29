package service_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/domain"
	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/repository/postgres"
	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/service"
	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/testutil/testdb"
)

// withoutRetries runs the service on a store that makes one attempt only,
// so a deadlock surfaces as an error instead of being retried away.
func (e *env) withoutRetries(opts ...service.Option) *env {
	store := postgres.NewStore(e.db, postgres.WithMaxAttempts(1))
	e.svc = service.NewTransferService(postgres.ServiceStore{Store: store}, opts...)
	return e
}

func runDirections(t *testing.T, e *env, perDirection int, pairs [][2]domain.WalletID) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	n := perDirection * len(pairs)
	race(n, func(i int) {
		p := pairs[i%len(pairs)]
		_, err := e.svc.CreateTransfer(ctx, request(fmt.Sprintf("dir-%d", i), p[0], p[1], 1))
		if err != nil {
			t.Errorf("%s -> %s: %v", p[0], p[1], err)
		}
	})
	if ctx.Err() != nil {
		t.Fatal("transfers did not finish within a minute: a deadlock is the likely cause")
	}
}

// C4: opposite transfers on one pair, all at once.
func TestDeadlock_OppositeTransfersNeverDeadlock(t *testing.T) {
	e := newEnv(t, testdb.WithMaxConns(110)).withoutRetries(service.WithHooks(widen(2 * time.Millisecond)))
	e.createWallet(t, "x", 1000)
	e.createWallet(t, "y", 1000)

	runDirections(t, e, 50, [][2]domain.WalletID{{"x", "y"}, {"y", "x"}})

	if x, y := e.balance(t, "x"), e.balance(t, "y"); x+y != 2000 || x != 1000 {
		t.Fatalf("x=%d y=%d, want 1000/1000 after 50 moves each way", x, y)
	}
}

// C5: a three-way cycle; lock ordering must hold for cycles, not just pairs.
func TestDeadlock_CyclicTransfersNeverDeadlock(t *testing.T) {
	e := newEnv(t, testdb.WithMaxConns(100)).withoutRetries(service.WithHooks(widen(2 * time.Millisecond)))
	for _, id := range []domain.WalletID{"x", "y", "z"} {
		e.createWallet(t, id, 1000)
	}

	runDirections(t, e, 30, [][2]domain.WalletID{{"x", "y"}, {"y", "z"}, {"z", "x"}})

	for _, id := range []domain.WalletID{"x", "y", "z"} {
		if got := e.balance(t, id); got != 1000 {
			t.Fatalf("%s = %d, want 1000 after a full cycle", id, got)
		}
	}
}

// C5b: the hidden foreign-key lock (00-research §4.1), reproduced with the
// four combinations from the original experiment. Two opposite transfers
// run at once; each inserts the referencing transfer row and/or locks the
// wallets in the given order. Only insert-first with FOR UPDATE deadlocks,
// which is the negative control proving this test can see the problem.
func TestDeadlock_HiddenForeignKeyLock(t *testing.T) {
	tests := []struct {
		name         string
		insertFirst  bool
		lockClause   string
		wantDeadlock bool
	}{
		{"insert first, FOR UPDATE (negative control)", true, "FOR UPDATE", true},
		{"insert first, FOR NO KEY UPDATE", true, "FOR NO KEY UPDATE", false},
		{"lock first, FOR UPDATE", false, "FOR UPDATE", false},
		{"lock first, FOR NO KEY UPDATE (our design)", false, "FOR NO KEY UPDATE", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t, testdb.WithMaxConns(8))
			e.createWallet(t, "c", 0)
			errs := make([]error, 2)
			pairs := [][2]domain.WalletID{{"a", "c"}, {"c", "a"}}
			race(2, func(i int) {
				errs[i] = lockAndInsert(context.Background(), e.db, fmt.Sprintf("fk-%d", i),
					pairs[i][0], pairs[i][1], tt.insertFirst, tt.lockClause)
			})

			deadlocked := false
			for _, err := range errs {
				var pgErr *pgconn.PgError
				switch {
				case err == nil:
				case errors.As(err, &pgErr) && pgErr.Code == "40P01":
					deadlocked = true
				default:
					t.Fatalf("unexpected error: %v", err)
				}
			}
			if deadlocked != tt.wantDeadlock {
				t.Fatalf("deadlocked = %v, want %v", deadlocked, tt.wantDeadlock)
			}
		})
	}
}

// lockAndInsert performs only the locking part of a transfer, in the
// chosen order, then rolls back. The sleep makes both transactions finish
// their first step before either starts the second.
func lockAndInsert(ctx context.Context, db *pgxpool.Pool, key string, from, to domain.WalletID, insertFirst bool, lockClause string) error {
	tx, err := db.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	insert := func() error {
		_, err := tx.Exec(ctx, `INSERT INTO transfers (idempotency_key, from_wallet_id, to_wallet_id, amount, currency)
		                        VALUES ($1, $2, $3, 1, 'USD')`, key, from, to)
		return err
	}
	lock := func() error {
		low, high := from, to
		if high < low {
			low, high = high, low
		}
		for _, id := range []domain.WalletID{low, high} {
			if _, err := tx.Exec(ctx, `SELECT 1 FROM wallets WHERE id = $1 `+lockClause, id); err != nil {
				return err
			}
		}
		return nil
	}
	first, second := lock, insert
	if insertFirst {
		first, second = insert, lock
	}
	if err := first(); err != nil {
		return err
	}
	time.Sleep(100 * time.Millisecond)
	return second()
}
