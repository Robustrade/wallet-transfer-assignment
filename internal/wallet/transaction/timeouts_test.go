package transaction_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"wallet-transfer-app/version1/internal/wallet/transaction"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// A transfer must not wait or run without limit: when a Postgres timeout cuts it
// short it rolls back, returns ErrTransferBusy, and a retry with the same key
// runs again from the start.

// poolWithSettings returns a pool on the test schema whose connections use the
// given Postgres settings, such as a lock_timeout much shorter than the default.
func poolWithSettings(t *testing.T, settings map[string]string) *pgxpool.Pool {
	t.Helper()
	cfg := pool.Config()
	for name, value := range settings {
		cfg.ConnConfig.RuntimeParams[name] = value
	}
	p, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	t.Cleanup(p.Close)
	return p
}

// requireNothingSaved fails unless no transfer, of any status, was recorded.
func requireNothingSaved(t *testing.T) {
	t.Helper()
	requireNoMoneyMoved(t)
	if n := count(t, `SELECT count(*) FROM transactions`); n != 0 {
		t.Errorf("transfers recorded = %d, want 0: a timed-out transfer must not claim its key", n)
	}
}

func TestTimeout_LockWaitIsCutShortAndRetrySucceeds(t *testing.T) {
	newService(t)
	ctx := context.Background()
	a, b := wallet(t, 1000), wallet(t, 500)
	svc := transaction.NewWalletTransfer(poolWithSettings(t, map[string]string{"lock_timeout": "200ms"}))

	// Another transaction holds wallet a's lock and does not let go.
	holder, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer holder.Rollback(ctx)
	if _, err := holder.Exec(ctx, `SELECT 1 FROM accounts WHERE account_id = $1 FOR UPDATE`, a); err != nil {
		t.Fatalf("lock wallet: %v", err)
	}

	start := time.Now()
	_, err = svc.InitiateTransfer(ctx, transferReq(a, b, 300, "k1"))
	if !errors.Is(err, transaction.ErrTransferBusy) {
		t.Fatalf("err = %v, want %v", err, transaction.ErrTransferBusy)
	}
	if waited := time.Since(start); waited > 2*time.Second {
		t.Errorf("gave up after %v, want about the 200ms lock_timeout", waited)
	}
	if err := holder.Rollback(ctx); err != nil {
		t.Fatalf("release lock: %v", err)
	}
	requireNothingSaved(t)

	if _, err := svc.InitiateTransfer(ctx, transferReq(a, b, 300, "k1")); err != nil {
		t.Fatalf("retry once the lock is free: %v", err)
	}
	if got := balance(t, a); got != 700 {
		t.Errorf("source balance = %d, want 700 (debited once)", got)
	}
	requireLedgerConsistent(t, map[uuid.UUID]uint64{a: 1000, b: 500})
}

func TestTimeout_SlowStatementIsCancelledAndRetrySucceeds(t *testing.T) {
	newService(t)
	ctx := context.Background()
	a, b := wallet(t, 1000), wallet(t, 500)
	svc := transaction.NewWalletTransfer(poolWithSettings(t, map[string]string{"statement_timeout": "200ms"}))

	// Writing the CREDIT entry takes 2s: far longer than the statement_timeout.
	_, err := pool.Exec(ctx, `
		CREATE FUNCTION slow_credit() RETURNS trigger LANGUAGE plpgsql AS
			$$ BEGIN PERFORM pg_sleep(2); RETURN NEW; END $$;
		CREATE TRIGGER slow_credit BEFORE INSERT ON ledger_entries
			FOR EACH ROW WHEN (NEW.entry_type = 'CREDIT') EXECUTE FUNCTION slow_credit();`)
	if err != nil {
		t.Fatalf("install slow trigger: %v", err)
	}
	removeTrigger := func() {
		_, _ = pool.Exec(ctx, `DROP TRIGGER IF EXISTS slow_credit ON ledger_entries; DROP FUNCTION IF EXISTS slow_credit()`)
	}
	t.Cleanup(removeTrigger)

	start := time.Now()
	_, err = svc.InitiateTransfer(ctx, transferReq(a, b, 300, "k1"))
	if !errors.Is(err, transaction.ErrTransferBusy) {
		t.Fatalf("err = %v, want %v", err, transaction.ErrTransferBusy)
	}
	if waited := time.Since(start); waited > 1500*time.Millisecond {
		t.Errorf("gave up after %v, want about the 200ms statement_timeout", waited)
	}
	if got := balance(t, a); got != 1000 {
		t.Errorf("source balance = %d, want 1000 (debit rolled back)", got)
	}
	requireNothingSaved(t)

	removeTrigger()
	if _, err := svc.InitiateTransfer(ctx, transferReq(a, b, 300, "k1")); err != nil {
		t.Fatalf("retry: %v", err)
	}
	requireLedgerConsistent(t, map[uuid.UUID]uint64{a: 1000, b: 500})
}

// A transaction that holds a wallet's lock and then stops working (a stuck
// request) is ended by Postgres, which frees the wallet for other transfers.
func TestTimeout_StalledTransactionReleasesItsLocks(t *testing.T) {
	svc := newService(t)
	ctx := context.Background()
	a, b := wallet(t, 1000), wallet(t, 500)

	stalled, err := poolWithSettings(t, map[string]string{"idle_in_transaction_session_timeout": "300ms"}).Begin(ctx)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	if _, err := stalled.Exec(ctx, `SELECT 1 FROM accounts WHERE account_id = $1 FOR UPDATE`, a); err != nil {
		t.Fatalf("lock wallet: %v", err)
	}
	// The stalled transaction now does nothing more.

	start := time.Now()
	if _, err := svc.InitiateTransfer(ctx, transferReq(a, b, 300, "k1")); err != nil {
		t.Fatalf("transfer behind a stalled transaction: %v, want it to go through once Postgres ends that transaction", err)
	}
	if waited := time.Since(start); waited > 2*time.Second {
		t.Errorf("waited %v, want about the 300ms idle_in_transaction_session_timeout", waited)
	}
	if err := stalled.Commit(ctx); err == nil {
		t.Error("the stalled transaction committed, want Postgres to have ended it")
	}
	requireLedgerConsistent(t, map[uuid.UUID]uint64{a: 1000, b: 500})
}
