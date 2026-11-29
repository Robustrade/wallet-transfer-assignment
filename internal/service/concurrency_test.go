package service_test

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/domain"
	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/repository/postgres"
	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/service"
	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/testutil/invariants"
	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/testutil/testdb"
	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/testutil/wait"
)

// widen holds the wallet locks a little longer inside every transfer, so
// that requests really overlap instead of trickling through one by one.
func widen(d time.Duration) service.Hooks {
	return service.Hooks{AfterInsertTransfer: func(ctx context.Context) error {
		select {
		case <-time.After(d):
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}}
}

func (e *env) withService(opts ...service.Option) *env {
	e.svc = service.NewTransferService(postgres.ServiceStore{Store: e.store}, opts...)
	return e
}

func (e *env) createWallet(t *testing.T, id domain.WalletID, fund domain.Amount) {
	t.Helper()
	if _, err := e.svc.CreateWallet(context.Background(), id, domain.WalletKindUser, "USD"); err != nil {
		t.Fatal(err)
	}
	if fund > 0 {
		e.fund(t, id, fund)
	}
}

// race starts n goroutines that all wait on one barrier and then call fn
// at the same moment. It returns when all of them have finished.
func race(n int, fn func(i int)) {
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			fn(i)
		}()
	}
	close(start)
	wg.Wait()
}

type outcome struct {
	res service.Result
	err error
}

// C1: 200 debits of 10 race against one wallet holding 1000.
func TestConcurrency_HotWalletNeverOverdraws(t *testing.T) {
	const workers, amount = 200, 10
	e := newEnv(t, testdb.WithMaxConns(workers+10)).withService(service.WithHooks(widen(2 * time.Millisecond)))

	outcomes := make([]outcome, workers)
	race(workers, func(i int) {
		res, err := e.svc.CreateTransfer(context.Background(), request("drain-"+strconv.Itoa(i), "a", "b", amount))
		outcomes[i] = outcome{res, err}
	})

	processed, failed := 0, 0
	for i, o := range outcomes {
		switch {
		case o.err != nil:
			t.Errorf("worker %d: unexpected error %v", i, o.err)
		case o.res.Status == http.StatusCreated:
			processed++
		case o.res.Status == http.StatusUnprocessableEntity:
			failed++
		default:
			t.Errorf("worker %d: status %d", i, o.res.Status)
		}
	}
	if processed != 100 || failed != 100 {
		t.Fatalf("processed=%d failed=%d, want exactly 100 and 100", processed, failed)
	}
	if a, b := e.balance(t, "a"), e.balance(t, "b"); a != 0 || b != 1000 {
		t.Fatalf("a=%d b=%d, want 0 and 1000", a, b)
	}
	// invariants.Assert runs at cleanup: zero sum, balance = ledger, no negatives.
}

// C2: two requests for the whole balance at the same instant.
func TestConcurrency_ExactBoundaryRace(t *testing.T) {
	for round := range 20 {
		e := newEnv(t, testdb.WithMaxConns(4))
		e.createWallet(t, "c", 100)
		outcomes := make([]outcome, 2)
		race(2, func(i int) {
			res, err := e.svc.CreateTransfer(context.Background(), request(fmt.Sprintf("r%d-%d", round, i), "c", "b", 100))
			outcomes[i] = outcome{res, err}
		})
		won := 0
		for _, o := range outcomes {
			if o.err != nil {
				t.Fatal(o.err)
			}
			if o.res.Status == http.StatusCreated {
				won++
			}
		}
		if won != 1 || e.balance(t, "c") != 0 {
			t.Fatalf("round %d: %d winners, c=%d; want exactly one winner and 0", round, won, e.balance(t, "c"))
		}
	}
}

// testSeed returns TEST_SEED if set, else a time-based seed, and logs it so
// a failing random run can be reproduced exactly.
func testSeed(t *testing.T) uint64 {
	t.Helper()
	seed := uint64(time.Now().UnixNano())
	if s := os.Getenv("TEST_SEED"); s != "" {
		v, err := strconv.ParseUint(s, 10, 64)
		if err != nil {
			t.Fatalf("TEST_SEED: %v", err)
		}
		seed = v
	}
	t.Logf("seed %d (rerun with TEST_SEED=%d)", seed, seed)
	return seed
}

// C3: the Jepsen-style bank test. Random transfers, some overdrawing,
// between ten wallets; money is neither created nor lost, and every
// wallet ends where replaying the accepted transfers says it should.
func TestConcurrency_BankTestConservesMoney(t *testing.T) {
	const wallets, workers, perWorker, start = 10, 50, 40, 1000
	e := newEnv(t, testdb.WithMaxConns(workers+10)).withService(service.WithHooks(widen(time.Millisecond)))
	ids := make([]domain.WalletID, wallets)
	for i := range ids {
		ids[i] = domain.WalletID(fmt.Sprintf("bank_%d", i))
		e.createWallet(t, ids[i], start)
	}
	seed := testSeed(t)

	type accepted struct {
		from, to domain.WalletID
		amount   int64
	}
	var mu sync.Mutex
	var moves []accepted
	race(workers, func(w int) {
		rng := rand.New(rand.NewPCG(seed, uint64(w)))
		for i := range perWorker {
			from, to := ids[rng.IntN(wallets)], ids[rng.IntN(wallets)]
			if from == to {
				continue
			}
			amount := rng.Int64N(1500) + 1 // sometimes more than any balance
			res, err := e.svc.CreateTransfer(context.Background(), request(fmt.Sprintf("bank-%d-%d", w, i), from, to, amount))
			if err != nil {
				t.Errorf("transfer: %v", err)
				return
			}
			if res.Status == http.StatusCreated {
				mu.Lock()
				moves = append(moves, accepted{from, to, amount})
				mu.Unlock()
			}
		}
	})

	model := map[domain.WalletID]int64{}
	for _, id := range ids {
		model[id] = start
	}
	for _, m := range moves {
		model[m.from] -= m.amount
		model[m.to] += m.amount
	}
	var total int64
	for _, id := range ids {
		got := e.balance(t, id)
		total += got
		if got != model[id] {
			t.Errorf("%s = %d, replay of %d accepted transfers says %d", id, got, len(moves), model[id])
		}
		if got < 0 {
			t.Errorf("%s is negative: %d", id, got)
		}
	}
	if total != wallets*start {
		t.Fatalf("total = %d, want %d: money was created or lost", total, wallets*start)
	}
	t.Logf("%d transfers accepted", len(moves))
}

// C9a: while a transfer holds the lock on a wallet, a balance read returns
// at once with the last committed value: no waiting, no dirty read.
func TestConcurrency_ReadDoesNotWaitForALockedWallet(t *testing.T) {
	paused, release := make(chan struct{}), make(chan struct{})
	e := newEnv(t).withService(service.WithHooks(service.Hooks{AfterInsertTransfer: func(context.Context) error {
		close(paused)
		<-release
		return nil
	}}))
	unpause := releaser(t, release)

	done := make(chan outcome, 1)
	go func() {
		res, err := e.svc.CreateTransfer(context.Background(), request("held", "a", "b", 10))
		done <- outcome{res, err}
	}()
	wait.For(t, paused, "the transfer to take its locks") // it now holds the lock on a and b

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	w, err := e.store.GetWallet(ctx, "a")
	if err != nil {
		t.Fatalf("balance read while the wallet is locked: %v (a read must never wait on a row lock)", err)
	}
	if w.Balance != 1000 {
		t.Errorf("read %d during the transfer, want the committed 1000", w.Balance)
	}
	unpause()
	if o := wait.For(t, done, "the held transfer to commit"); o.err != nil || o.res.Status != http.StatusCreated {
		t.Fatalf("held transfer: %v %d", o.err, o.res.Status)
	}
	if got := e.balance(t, "a"); got != 990 {
		t.Fatalf("a = %d after commit, want 990", got)
	}
}

// C9b: during a hot-wallet drain every reader sees only committed values,
// so a's balance stays in [0, 1000] and never goes back up.
func TestConcurrency_ReadsDuringADrainOnlyGoDown(t *testing.T) {
	const writers, readers = 100, 20
	e := newEnv(t, testdb.WithMaxConns(writers+readers+10)).withService(service.WithHooks(widen(2 * time.Millisecond)))

	done := make(chan struct{})
	var wg sync.WaitGroup
	for range readers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			last := int64(1000)
			for {
				select {
				case <-done:
					return
				default:
				}
				w, err := e.store.GetWallet(context.Background(), "a")
				if err != nil {
					t.Error(err)
					return
				}
				if w.Balance < 0 || w.Balance > last {
					t.Errorf("read %d after %d: balance must stay in [0, 1000] and only decrease", w.Balance, last)
					return
				}
				last = w.Balance
			}
		}()
	}
	race(writers, func(i int) {
		if _, err := e.svc.CreateTransfer(context.Background(), request("w-"+strconv.Itoa(i), "a", "b", 10)); err != nil {
			t.Error(err)
		}
	})
	close(done)
	wg.Wait()
}

// naiveTransfer is the bug the design exists to prevent: read the balances
// without a lock, decide in Go, then write absolute values back. It is
// careful in every other way (legs balance, so the deferred trigger
// passes), which is exactly why only a concurrency test can catch it.
func naiveTransfer(ctx context.Context, db *pgxpool.Pool, key string, from, to domain.WalletID, amount int64) error {
	tx, err := db.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var fromBal, toBal int64
	if err := tx.QueryRow(ctx, `SELECT balance FROM wallets WHERE id = $1`, from).Scan(&fromBal); err != nil {
		return err
	}
	if err := tx.QueryRow(ctx, `SELECT balance FROM wallets WHERE id = $1`, to).Scan(&toBal); err != nil {
		return err
	}
	if fromBal < amount {
		return domain.ErrInsufficientFunds
	}
	time.Sleep(2 * time.Millisecond) // the window between check and write
	var id string
	if err := tx.QueryRow(ctx, `INSERT INTO transfers (idempotency_key, from_wallet_id, to_wallet_id, amount, currency)
	                            VALUES ($1, $2, $3, $4, 'USD') RETURNING id`, key, from, to, amount).Scan(&id); err != nil {
		return err
	}
	for _, s := range []struct {
		q    string
		args []any
	}{
		{`UPDATE wallets SET balance = $2 WHERE id = $1`, []any{from, fromBal - amount}},
		{`UPDATE wallets SET balance = $2 WHERE id = $1`, []any{to, toBal + amount}},
		{`INSERT INTO ledger_entries (transfer_id, wallet_id, direction, amount, currency, balance_after)
		  VALUES ($1, $2, 'DEBIT', $3, 'USD', $4), ($1, $5, 'CREDIT', $3, 'USD', $6)`,
			[]any{id, from, amount, fromBal - amount, to, toBal + amount}},
		{`UPDATE transfers SET status = 'PROCESSED' WHERE id = $1`, []any{id}},
	} {
		if _, err := tx.Exec(ctx, s.q, s.args...); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// recorder captures invariant violations instead of failing the test.
type recorder struct {
	testing.TB
	violations []string
}

func (r *recorder) Errorf(format string, args ...any) {
	r.violations = append(r.violations, fmt.Sprintf(format, args...))
}
func (r *recorder) Helper() {}

// C10: the negative control. The same drain as C1, run through the naive
// no-lock transfer, must break the ledger. If it ever stays consistent,
// the concurrency tests above have stopped being able to see the bug. The
// database balance guards (migration 00004) would refuse the broken
// commits, so they are off here; C10b checks them.
func TestConcurrency_NegativeControl_NaiveTransferLosesMoney(t *testing.T) {
	const workers = 100
	db := testdb.New(t, testdb.WithMaxConns(workers+10))
	testdb.DisableBalanceGuards(t, db)
	store := postgres.NewStore(db)
	svc := service.NewTransferService(postgres.ServiceStore{Store: store})
	ctx := context.Background()
	for _, w := range []struct {
		id   domain.WalletID
		kind domain.WalletKind
	}{{"system_usd", domain.WalletKindSystem}, {"a", domain.WalletKindUser}, {"b", domain.WalletKindUser}} {
		if _, err := svc.CreateWallet(ctx, w.id, w.kind, "USD"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := svc.Fund(ctx, "seed", "a", 1000); err != nil {
		t.Fatal(err)
	}

	race(workers, func(i int) {
		err := naiveTransfer(ctx, db, "naive-"+strconv.Itoa(i), "a", "b", 10)
		if err != nil && !errors.Is(err, domain.ErrInsufficientFunds) {
			t.Errorf("naive transfer: %v", err)
		}
	})

	rec := &recorder{TB: t}
	invariants.Assert(rec, db)
	if len(rec.violations) == 0 {
		t.Fatal("the naive transfer kept the ledger consistent: the concurrency tests can no longer detect lost updates")
	}
	t.Logf("naive transfer broke the ledger as expected: %v", rec.violations)
}

// C10b: the same naive transfer with the database guards on. Lost updates
// must now be refused at the database (SQLSTATE 23000) instead of
// committing, so the ledger stays consistent even though the Go code is
// wrong. This is the "a Go bug cannot commit an illegal state" claim.
func TestConcurrency_DatabaseRefusesTheNaiveTransfer(t *testing.T) {
	const workers = 100
	db := testdb.New(t, testdb.WithMaxConns(workers+10))
	svc := service.NewTransferService(postgres.ServiceStore{Store: postgres.NewStore(db)})
	ctx := context.Background()
	for _, w := range []struct {
		id   domain.WalletID
		kind domain.WalletKind
	}{{"system_usd", domain.WalletKindSystem}, {"a", domain.WalletKindUser}, {"b", domain.WalletKindUser}} {
		if _, err := svc.CreateWallet(ctx, w.id, w.kind, "USD"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := svc.Fund(ctx, "seed", "a", 1000); err != nil {
		t.Fatal(err)
	}

	var refused atomic.Int32
	race(workers, func(i int) {
		err := naiveTransfer(ctx, db, "naive-"+strconv.Itoa(i), "a", "b", 10)
		var pgErr *pgconn.PgError
		switch {
		case err == nil, errors.Is(err, domain.ErrInsufficientFunds):
		case errors.As(err, &pgErr) && pgErr.Code == "23000":
			refused.Add(1)
		default:
			t.Errorf("naive transfer: %v", err)
		}
	})

	if refused.Load() == 0 {
		t.Fatal("no naive transfer was refused: the race never produced a lost update, so this test proved nothing")
	}
	t.Logf("database refused %d of %d naive transfers", refused.Load(), workers)
	invariants.Assert(t, db)
}
