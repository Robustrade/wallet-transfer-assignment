package postgres_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/domain"
	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/repository/postgres"
	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/testutil/testdb"
)

func countWallets(t *testing.T, db *pgxpool.Pool) int {
	t.Helper()
	var n int
	if err := db.QueryRow(context.Background(), `SELECT count(*) FROM wallets`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestWithinTx_CommitsWhenFnSucceeds(t *testing.T) {
	db := testdb.New(t)
	store := postgres.NewStore(db)
	err := store.WithinTx(context.Background(), func(ctx context.Context, tx *postgres.Tx) error {
		return tx.Exec(ctx, `INSERT INTO wallets (id, currency) VALUES ('w', 'USD')`)
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := countWallets(t, db); got != 1 {
		t.Fatalf("wallets = %d, want 1", got)
	}
}

func TestWithinTx_RollsBackWhenFnFails(t *testing.T) {
	db := testdb.New(t)
	store := postgres.NewStore(db)
	boom := errors.New("boom")
	err := store.WithinTx(context.Background(), func(ctx context.Context, tx *postgres.Tx) error {
		if err := tx.Exec(ctx, `INSERT INTO wallets (id, currency) VALUES ('w', 'USD')`); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("error = %v, want boom", err)
	}
	if got := countWallets(t, db); got != 0 {
		t.Fatalf("wallets = %d after rollback, want 0", got)
	}
}

func TestWithinTx_RetriesSerializationFailureAndDeadlock(t *testing.T) {
	for _, code := range []string{"40001", "40P01"} {
		t.Run(code, func(t *testing.T) {
			db := testdb.New(t)
			store := postgres.NewStore(db)
			var attempts atomic.Int32
			err := store.WithinTx(context.Background(), func(ctx context.Context, tx *postgres.Tx) error {
				if err := tx.Exec(ctx, `INSERT INTO wallets (id, currency) VALUES ('w', 'USD')`); err != nil {
					return err
				}
				if attempts.Add(1) == 1 {
					return &pgconn.PgError{Code: code}
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if attempts.Load() != 2 {
				t.Fatalf("attempts = %d, want 2", attempts.Load())
			}
			// The first attempt rolled back, so the row exists exactly once.
			if got := countWallets(t, db); got != 1 {
				t.Fatalf("wallets = %d, want 1", got)
			}
		})
	}
}

func TestWithinTx_GivesUpAfterMaxAttempts(t *testing.T) {
	db := testdb.New(t)
	store := postgres.NewStore(db, postgres.WithMaxAttempts(3))
	var attempts atomic.Int32
	err := store.WithinTx(context.Background(), func(context.Context, *postgres.Tx) error {
		attempts.Add(1)
		return &pgconn.PgError{Code: "40001"}
	})
	if !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("error = %v, want ErrUnavailable", err)
	}
	if attempts.Load() != 3 {
		t.Fatalf("attempts = %d, want 3", attempts.Load())
	}
}

func TestWithinTx_DoesNotRetryOtherErrors(t *testing.T) {
	db := testdb.New(t)
	store := postgres.NewStore(db)
	var attempts atomic.Int32
	err := store.WithinTx(context.Background(), func(context.Context, *postgres.Tx) error {
		attempts.Add(1)
		return domain.ErrInsufficientFunds
	})
	if !errors.Is(err, domain.ErrInsufficientFunds) || errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("error = %v, want ErrInsufficientFunds unwrapped", err)
	}
	if attempts.Load() != 1 {
		t.Fatalf("attempts = %d, want 1", attempts.Load())
	}
}

func TestWithinTx_CommitTimeIntegrityErrorIsNotRetried(t *testing.T) {
	db := testdb.New(t)
	store := postgres.NewStore(db)
	var attempts atomic.Int32
	err := store.WithinTx(context.Background(), func(ctx context.Context, tx *postgres.Tx) error {
		attempts.Add(1)
		if err := tx.Exec(ctx, `INSERT INTO wallets (id, currency) VALUES ('a', 'USD'), ('b', 'USD')`); err != nil {
			return err
		}
		// A PENDING transfer cannot commit: the deferred trigger fires at COMMIT.
		return tx.Exec(ctx, `INSERT INTO transfers (idempotency_key, from_wallet_id, to_wallet_id, amount, currency)
		                     VALUES ('k', 'a', 'b', 1, 'USD')`)
	})
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23000" {
		t.Fatalf("error = %v, want SQLSTATE 23000 from COMMIT", err)
	}
	if errors.Is(err, domain.ErrUnavailable) {
		t.Fatal("an integrity violation must not be reported as retryable")
	}
	if attempts.Load() != 1 || countWallets(t, db) != 0 {
		t.Fatalf("attempts = %d, wallets = %d; want 1 attempt and a full rollback", attempts.Load(), countWallets(t, db))
	}
}

func TestWithinTx_LockTimeoutIsUnavailable(t *testing.T) {
	db := testdb.New(t, testdb.WithRuntimeParam("lock_timeout", "100ms"))
	store := postgres.NewStore(db)
	ctx := context.Background()
	if _, err := db.Exec(ctx, `INSERT INTO wallets (id, currency) VALUES ('w', 'USD')`); err != nil {
		t.Fatal(err)
	}

	holder, err := db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = holder.Rollback(ctx) }()
	if _, err := holder.Exec(ctx, `SELECT 1 FROM wallets WHERE id = 'w' FOR NO KEY UPDATE`); err != nil {
		t.Fatal(err)
	}

	start := time.Now()
	err = store.WithinTx(ctx, func(ctx context.Context, tx *postgres.Tx) error {
		return tx.Exec(ctx, `SELECT 1 FROM wallets WHERE id = 'w' FOR NO KEY UPDATE`)
	})
	if !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("error = %v, want ErrUnavailable", err)
	}
	if waited := time.Since(start); waited > 5*time.Second {
		t.Fatalf("waited %v; lock_timeout did not apply", waited)
	}
}

// A panic inside the unit of work must still roll back, or the connection
// stays checked out holding its row locks and every later transfer on
// those wallets blocks until the lock timeout.
func TestWithinTx_RollsBackWhenFnPanics(t *testing.T) {
	db := testdb.New(t, testdb.WithRuntimeParam("lock_timeout", "500ms"))
	store := postgres.NewStore(db)
	ctx := context.Background()
	if _, err := db.Exec(ctx, `INSERT INTO wallets (id, currency) VALUES ('w', 'USD')`); err != nil {
		t.Fatal(err)
	}

	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("expected the panic to propagate")
			}
		}()
		_ = store.WithinTx(ctx, func(ctx context.Context, tx *postgres.Tx) error {
			if err := tx.Exec(ctx, `SELECT 1 FROM wallets WHERE id = 'w' FOR NO KEY UPDATE`); err != nil {
				return err
			}
			panic("bug inside a transfer")
		})
	}()

	err := store.WithinTx(ctx, func(ctx context.Context, tx *postgres.Tx) error {
		return tx.Exec(ctx, `SELECT 1 FROM wallets WHERE id = 'w' FOR NO KEY UPDATE`)
	})
	if err != nil {
		t.Fatalf("wallet still locked after a panicking transaction: %v", err)
	}
	if n := db.Stat().AcquiredConns(); n != 0 {
		t.Fatalf("%d connections still checked out after the panic", n)
	}
}

func TestWithinTx_CancelledContext(t *testing.T) {
	db := testdb.New(t)
	store := postgres.NewStore(db)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := store.WithinTx(ctx, func(context.Context, *postgres.Tx) error {
		t.Fatal("fn must not run with a canceled context")
		return nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
}
