package postgres_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/repository/postgres"
	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/testutil/faultproxy"
	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/testutil/testdb"
)

// If the connection stalls during rollback, cleanup must give up after its
// own timeout. Otherwise the connection stays checked out forever, which
// also blocks pool.Close during shutdown.
func TestWithinTx_RollbackGivesUpOnAStalledConnection(t *testing.T) {
	db := testdb.New(t)
	pool, proxy := faultproxy.Pool(t, db, 1)

	store := postgres.NewStore(pool, postgres.WithRollbackTimeout(200*time.Millisecond))
	boom := errors.New("boom")
	done := make(chan error, 1)
	start := time.Now()
	go func() {
		done <- store.WithinTx(context.Background(), func(ctx context.Context, tx *postgres.Tx) error {
			if err := tx.Exec(ctx, `SELECT 1`); err != nil {
				return err
			}
			proxy.Stall() // the ROLLBACK reply will never arrive
			return boom
		})
	}()

	select {
	case err := <-done:
		if !errors.Is(err, boom) {
			t.Fatalf("error = %v, want boom", err)
		}
		if waited := time.Since(start); waited > 3*time.Second {
			t.Fatalf("rollback took %v", waited)
		}
	case <-time.After(10 * time.Second):
		proxy.Kill() // unblock the stuck rollback so pool.Close can return
		<-done
		t.Fatal("WithinTx still blocked in rollback after 10s")
	}
	// pgx destroys the broken connection in the background; it must not
	// stay checked out, or pool.Close would wait for it during shutdown.
	deadline := time.Now().Add(5 * time.Second)
	for pool.Stat().AcquiredConns() != 0 {
		if time.Now().After(deadline) {
			t.Fatalf("%d connections still checked out", pool.Stat().AcquiredConns())
		}
		time.Sleep(20 * time.Millisecond)
	}
}
