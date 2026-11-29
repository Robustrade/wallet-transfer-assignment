package service_test

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/domain"
	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/repository/postgres"
	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/service"
	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/testutil/faultproxy"
	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/testutil/wait"
)

// assertNothingCommitted checks that a failed attempt left no trace.
func assertNothingCommitted(t *testing.T, e *env, key string) {
	t.Helper()
	if n := e.count(t, `SELECT count(*) FROM transfers WHERE idempotency_key = $1`, key); n != 0 {
		t.Fatalf("%d transfers committed for %s", n, key)
	}
	if n := e.count(t, `SELECT count(*) FROM idempotency_records WHERE key = $1`, key); n != 0 {
		t.Fatalf("idempotency record committed for %s: the key would be stuck", key)
	}
	if e.balance(t, "a") != 1000 || e.balance(t, "b") != 0 {
		t.Fatalf("balances changed: a=%d b=%d", e.balance(t, "a"), e.balance(t, "b"))
	}
}

// assertRetrySucceedsOnce retries with the same key on a healthy service.
func assertRetrySucceedsOnce(t *testing.T, e *env, key string) {
	t.Helper()
	healthy := service.NewTransferService(postgres.ServiceStore{Store: e.store})
	res, err := healthy.CreateTransfer(context.Background(), request(key, "a", "b", 100))
	if err != nil || res.Status != http.StatusCreated || res.Replayed {
		t.Fatalf("retry: %d replayed=%v err=%v, want a fresh 201", res.Status, res.Replayed, err)
	}
	if n := e.count(t, `SELECT count(*) FROM transfers WHERE idempotency_key = $1`, key); n != 1 {
		t.Fatalf("%d transfers after the retry, want 1", n)
	}
	if e.balance(t, "a") != 900 {
		t.Fatalf("a = %d, want 900", e.balance(t, "a"))
	}
}

// pauseOnce returns a hook that blocks the first transfer that reaches it
// until release is closed, after closing paused.
func pauseOnce(paused, release chan struct{}) service.Hooks {
	var calls atomic.Int32
	return service.Hooks{AfterInsertTransfer: func(context.Context) error {
		if calls.Add(1) == 1 {
			close(paused)
			<-release
		}
		return nil
	}}
}

// F2: the database connection dies in the middle of the transfer.
func TestFault_BackendKilledMidTransaction(t *testing.T) {
	paused, release := make(chan struct{}), make(chan struct{})
	e := newEnv(t).withService(service.WithHooks(pauseOnce(paused, release)))
	unpause := releaser(t, release)

	done := make(chan error, 1)
	go func() {
		_, err := e.svc.CreateTransfer(context.Background(), request("killed", "a", "b", 100))
		done <- err
	}()
	wait.For(t, paused, "the transfer to reach the hook")
	// The transfer's connection is idle inside its open transaction.
	n := e.count(t, `SELECT count(*) FROM (
	                   SELECT pg_terminate_backend(pid) FROM pg_stat_activity
	                    WHERE datname = current_database() AND state = 'idle in transaction'
	                      AND pid <> pg_backend_pid()) killed`)
	if n != 1 {
		t.Fatalf("terminated %d backends, want exactly the paused transfer's", n)
	}
	unpause()

	if err := wait.For(t, done, "the killed transfer to return"); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("error = %v, want ErrUnavailable (a retry is safe)", err)
	}
	assertNothingCommitted(t, e, "killed")
	assertRetrySucceedsOnce(t, e, "killed")
}

// F3: the client goes away (request context canceled) mid-transaction.
func TestFault_ContextCanceledMidTransaction(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	e := newEnv(t).withService(service.WithHooks(service.Hooks{AfterInsertTransfer: func(context.Context) error {
		cancel()
		return nil
	}}))

	_, err := e.svc.CreateTransfer(ctx, request("canceled", "a", "b", 100))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
	assertNothingCommitted(t, e, "canceled")
	waitForIdlePool(t, e.db)
	assertRetrySucceedsOnce(t, e, "canceled")
}

// waitForIdlePool fails if a connection stays checked out: a leaked
// transaction would hold its wallet locks forever.
func waitForIdlePool(t *testing.T, db *pgxpool.Pool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for db.Stat().AcquiredConns() != 0 {
		if time.Now().After(deadline) {
			t.Fatalf("%d connections still checked out", db.Stat().AcquiredConns())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// F4: the request deadline expires while waiting behind a held wallet lock.
func TestFault_DeadlineWhileWaitingForALock(t *testing.T) {
	e := newEnv(t)
	bg := context.Background()
	holder, err := e.db.Begin(bg)
	if err != nil {
		t.Fatal(err)
	}
	// Runs even if an assertion below fails; a holder left open would keep
	// its connection checked out and hang the pool's cleanup.
	defer func() { _ = holder.Rollback(bg) }()
	if _, err := holder.Exec(bg, `SELECT 1 FROM wallets WHERE id = 'a' FOR NO KEY UPDATE`); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(bg, 200*time.Millisecond)
	defer cancel()
	_, err = e.svc.CreateTransfer(ctx, request("late", "a", "b", 100))
	if !errors.Is(err, domain.ErrUnavailable) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("error = %v, want ErrUnavailable wrapping DeadlineExceeded", err)
	}
	if err := holder.Rollback(bg); err != nil {
		t.Fatal(err)
	}
	assertNothingCommitted(t, e, "late")
	assertRetrySucceedsOnce(t, e, "late")
}

// F5/F6: a serialization failure is retried; persistent ones give up.
func TestFault_SerializationFailure(t *testing.T) {
	failing := func(times int32, calls *atomic.Int32) service.Hooks {
		return service.Hooks{AfterInsertTransfer: func(context.Context) error {
			if calls.Add(1) <= times {
				return &pgconn.PgError{Code: "40001", Message: "injected serialization failure"}
			}
			return nil
		}}
	}

	t.Run("once: retried and committed exactly once", func(t *testing.T) {
		var calls atomic.Int32
		e := newEnv(t).withService(service.WithHooks(failing(1, &calls)))
		res, err := e.svc.CreateTransfer(context.Background(), request("flaky", "a", "b", 100))
		if err != nil || res.Status != http.StatusCreated {
			t.Fatalf("%d %v, want 201 after one retry", res.Status, err)
		}
		if calls.Load() != 2 {
			t.Fatalf("hook ran %d times, want 2 (one failed attempt, one retry)", calls.Load())
		}
		if n := e.count(t, `SELECT count(*) FROM transfers WHERE idempotency_key = 'flaky'`); n != 1 {
			t.Fatalf("%d transfers, want 1", n)
		}
	})

	t.Run("always: gives up after 3 attempts, nothing committed", func(t *testing.T) {
		var calls atomic.Int32
		e := newEnv(t).withService(service.WithHooks(failing(1000, &calls)))
		_, err := e.svc.CreateTransfer(context.Background(), request("doomed", "a", "b", 100))
		if !errors.Is(err, domain.ErrUnavailable) {
			t.Fatalf("error = %v, want ErrUnavailable", err)
		}
		if calls.Load() != 3 {
			t.Fatalf("hook ran %d times, want 3", calls.Load())
		}
		assertNothingCommitted(t, e, "doomed")
	})
}

// F7: the database is unreachable.
func TestFault_DatabaseUnreachable(t *testing.T) {
	cfg, err := pgxpool.ParseConfig("postgres://nobody@127.0.0.1:1/none?connect_timeout=1")
	if err != nil {
		t.Fatal(err)
	}
	pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	svc := service.NewTransferService(postgres.ServiceStore{Store: postgres.NewStore(pool)})

	_, err = svc.CreateTransfer(context.Background(), request("offline", "a", "b", 100))
	if !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("error = %v, want ErrUnavailable", err)
	}
}

// F8: the transfer commits, but the acknowledgement of COMMIT never reaches
// the service (the network drops it). The service cannot know the outcome
// and reports it as unconfirmed. A retry with the same key must then replay
// the transfer that did commit, not run it again.
func TestFault_CommitAcknowledgementLost(t *testing.T) {
	e := newEnv(t)
	proxied, proxy := faultproxy.Pool(t, e.db, 2)
	// Arm the proxy inside the transaction, not before it: pgx opens it
	// with "begin isolation level read committed", which also contains
	// "commit". After the hook, the next statement with it is the COMMIT.
	armed := make(chan (<-chan struct{}), 1)
	svc := service.NewTransferService(postgres.ServiceStore{Store: postgres.NewStore(proxied)},
		service.WithHooks(service.Hooks{AfterInsertTransfer: func(context.Context) error {
			armed <- proxy.StallAfterClientSends("commit") // the server gets COMMIT; its reply is dropped
			return nil
		}}))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := svc.CreateTransfer(ctx, request("lost-ack", "a", "b", 100))
		done <- err
	}()
	commitSent := wait.For(t, armed, "the transfer to reach the hook")
	wait.For(t, commitSent, "the COMMIT to be sent")
	// Only once the commit is visible does the client give up, the way a
	// request deadline would. Giving up earlier could interrupt COMMIT while
	// its deferred checks run, which is a different fault (nothing commits).
	deadline := time.Now().Add(wait.Timeout)
	for e.count(t, `SELECT count(*) FROM transfers WHERE idempotency_key = 'lost-ack' AND status = 'PROCESSED'`) == 0 {
		if time.Now().After(deadline) {
			t.Fatalf("the transfer never committed within %v", wait.Timeout)
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	// Canceled here (the client stopped waiting); a request deadline would
	// give ErrUnavailable. The HTTP layer answers both with the same 503,
	// "the outcome is unconfirmed; retry with the same idempotency key".
	if err := wait.For(t, done, "the transfer to give up"); !errors.Is(err, context.Canceled) && !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("error = %v, want an unconfirmed outcome (canceled or unavailable)", err)
	}

	// The commit did happen, even though the service could not confirm it.
	if n := e.count(t, `SELECT count(*) FROM transfers WHERE idempotency_key = 'lost-ack' AND status = 'PROCESSED'`); n != 1 {
		t.Fatalf("%d processed transfers, want 1: the test did not drop the reply after COMMIT", n)
	}

	// The client retries with the same key on a healthy connection.
	healthy := service.NewTransferService(postgres.ServiceStore{Store: e.store})
	res, err := healthy.CreateTransfer(context.Background(), request("lost-ack", "a", "b", 100))
	if err != nil || res.Status != http.StatusCreated || !res.Replayed {
		t.Fatalf("retry: %d replayed=%v err=%v, want a replayed 201", res.Status, res.Replayed, err)
	}
	var id string
	if err := e.db.QueryRow(context.Background(), `SELECT id::text FROM transfers WHERE idempotency_key = 'lost-ack'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if tr := decodeTransfer(t, res.Body); tr.ID != id {
		t.Fatalf("replayed transfer %s, want the one that committed (%s)", tr.ID, id)
	}
	if e.balance(t, "a") != 900 || e.balance(t, "b") != 100 {
		t.Fatalf("a = %d, b = %d: money moved more than once", e.balance(t, "a"), e.balance(t, "b"))
	}
}
