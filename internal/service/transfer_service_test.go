package service_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Robustrade/wallet-transfer-assignment/internal/domain"
	"github.com/Robustrade/wallet-transfer-assignment/internal/repository/postgres"
	"github.com/Robustrade/wallet-transfer-assignment/internal/service"
	"github.com/Robustrade/wallet-transfer-assignment/internal/testdb"
)

// These workflow tests run against real PostgreSQL (DESIGN.md §10). They are skipped
// unless TEST_DATABASE_URL points at a database whose name ends in "_test".

type fixture struct {
	svc  *service.TransferService
	pool *pgxpool.Pool
}

func setup(t *testing.T, wallets map[string]int64) fixture {
	t.Helper()
	pool := testdb.Open(t)
	for id, balance := range wallets {
		testdb.SeedWallet(t, pool, id, balance)
	}
	return fixture{svc: service.NewTransferService(postgres.NewUnitOfWork(pool)), pool: pool}
}

func cmd(key, from, to string, amount int64) service.CreateTransferCommand {
	return service.CreateTransferCommand{IdempotencyKey: key, FromWalletID: from, ToWalletID: to, Amount: amount}
}

type responseBody struct {
	TransferID    int64  `json:"transferId"`
	Status        string `json:"status"`
	FailureReason string `json:"failureReason"`
}

func decodeBody(t *testing.T, res service.Result) responseBody {
	t.Helper()
	var b responseBody
	if err := json.Unmarshal(res.Body, &b); err != nil {
		t.Fatalf("decode body %q: %v", res.Body, err)
	}
	return b
}

func (f fixture) balance(t *testing.T, walletID string) int64 {
	t.Helper()
	var balance int64
	if err := f.pool.QueryRow(context.Background(),
		`SELECT balance FROM wallets WHERE wallet_id = $1`, walletID).Scan(&balance); err != nil {
		t.Fatalf("read balance of %s: %v", walletID, err)
	}
	return balance
}

func (f fixture) count(t *testing.T, query string, args ...any) int64 {
	t.Helper()
	var n int64
	if err := f.pool.QueryRow(context.Background(), query, args...).Scan(&n); err != nil {
		t.Fatalf("count query %q: %v", query, err)
	}
	return n
}

func mustCreate(t *testing.T, f fixture, c service.CreateTransferCommand) service.Result {
	t.Helper()
	res, err := f.svc.CreateTransfer(context.Background(), c)
	if err != nil {
		t.Fatalf("CreateTransfer(%s): %v", c.IdempotencyKey, err)
	}
	return res
}

func TestCreateTransfer_ProcessedMovesMoneyAndWritesBalancedLedger(t *testing.T) {
	f := setup(t, map[string]int64{"w1": 1000, "w2": 0})

	res := mustCreate(t, f, cmd("k1", "w1", "w2", 100))
	b := decodeBody(t, res)
	if res.StatusCode != 201 || b.Status != "PROCESSED" || b.TransferID == 0 {
		t.Fatalf("status=%d body=%+v, want 201 PROCESSED with a transfer ID", res.StatusCode, b)
	}
	if got := f.balance(t, "w1"); got != 900 {
		t.Fatalf("w1 balance = %d, want 900", got)
	}
	if got := f.balance(t, "w2"); got != 100 {
		t.Fatalf("w2 balance = %d, want 100", got)
	}
	if n := f.count(t, `SELECT count(*) FROM ledger_entries WHERE transfer_id = $1`, b.TransferID); n != 2 {
		t.Fatalf("ledger rows = %d, want 2", n)
	}
	if n := f.count(t, `SELECT count(*) FROM ledger_entries WHERE transfer_id = $1 AND entry_type = 'DEBIT' AND wallet_id = 'w1' AND amount = 100`, b.TransferID); n != 1 {
		t.Fatalf("missing DEBIT on w1")
	}
	if n := f.count(t, `SELECT count(*) FROM ledger_entries WHERE transfer_id = $1 AND entry_type = 'CREDIT' AND wallet_id = 'w2' AND amount = 100`, b.TransferID); n != 1 {
		t.Fatalf("missing CREDIT on w2")
	}
}

func TestCreateTransfer_SameKeySameBodyReplaysStoredResponse(t *testing.T) {
	f := setup(t, map[string]int64{"w1": 1000, "w2": 0})

	first := decodeBody(t, mustCreate(t, f, cmd("replay-1", "w1", "w2", 100)))
	res := mustCreate(t, f, cmd("replay-1", "w1", "w2", 100))
	second := decodeBody(t, res)

	if res.StatusCode != 201 || second.TransferID != first.TransferID {
		t.Fatalf("replay = %d %+v, want 201 with transfer %d", res.StatusCode, second, first.TransferID)
	}
	if n := f.count(t, `SELECT count(*) FROM transfers`); n != 1 {
		t.Fatalf("transfers = %d, want 1", n)
	}
	if got := f.balance(t, "w1"); got != 900 {
		t.Fatalf("w1 balance = %d, want 900 (moved once)", got)
	}
}

func TestCreateTransfer_SameKeyDifferentBodyReturnsConflict(t *testing.T) {
	f := setup(t, map[string]int64{"w1": 1000, "w2": 0})
	mustCreate(t, f, cmd("conflict-1", "w1", "w2", 100))

	_, err := f.svc.CreateTransfer(context.Background(), cmd("conflict-1", "w1", "w2", 200))
	if !errors.Is(err, domain.ErrIdempotencyConflict) {
		t.Fatalf("err = %v, want ErrIdempotencyConflict", err)
	}
	if got := f.balance(t, "w1"); got != 900 {
		t.Fatalf("w1 balance = %d, want 900 (unchanged by the conflict)", got)
	}
}

func TestCreateTransfer_InsufficientFundsRecordsFailedTransfer(t *testing.T) {
	f := setup(t, map[string]int64{"w1": 50, "w2": 0})

	res := mustCreate(t, f, cmd("fail-1", "w1", "w2", 100))
	b := decodeBody(t, res)
	if res.StatusCode != 402 || b.Status != "FAILED" || b.FailureReason != domain.FailureInsufficientFunds {
		t.Fatalf("status=%d body=%+v, want 402 FAILED INSUFFICIENT_FUNDS", res.StatusCode, b)
	}
	if got := f.balance(t, "w1"); got != 50 {
		t.Fatalf("w1 balance = %d, want 50 (unchanged)", got)
	}
	if n := f.count(t, `SELECT count(*) FROM ledger_entries`); n != 0 {
		t.Fatalf("ledger rows = %d, want 0", n)
	}

	// The failure is replayed, so a retry does not re-check a balance that has since changed.
	if _, err := f.pool.Exec(context.Background(), `UPDATE wallets SET balance = 1000 WHERE wallet_id = 'w1'`); err != nil {
		t.Fatalf("top up w1: %v", err)
	}
	replay := mustCreate(t, f, cmd("fail-1", "w1", "w2", 100))
	if replay.StatusCode != 402 {
		t.Fatalf("replay status = %d, want 402", replay.StatusCode)
	}
}

func TestCreateTransfer_UnknownWalletStoresNothing(t *testing.T) {
	f := setup(t, map[string]int64{"w1": 1000})

	_, err := f.svc.CreateTransfer(context.Background(), cmd("missing-1", "w1", "ghost", 100))
	if !errors.Is(err, domain.ErrWalletNotFound) {
		t.Fatalf("err = %v, want ErrWalletNotFound", err)
	}
	if n := f.count(t, `SELECT count(*) FROM idempotency_records`); n != 0 {
		t.Fatalf("idempotency rows = %d, want 0", n)
	}
	if n := f.count(t, `SELECT count(*) FROM transfers`); n != 0 {
		t.Fatalf("transfers = %d, want 0", n)
	}

	// The key was not stored, so a retry after the wallet exists is evaluated fresh.
	testdb.SeedWallet(t, f.pool, "ghost", 0)
	if res := mustCreate(t, f, cmd("missing-1", "w1", "ghost", 100)); res.StatusCode != 201 {
		t.Fatalf("retry status = %d, want 201", res.StatusCode)
	}
}

func TestCreateTransfer_InvalidInputStoresNothing(t *testing.T) {
	f := setup(t, map[string]int64{"w1": 1000, "w2": 0})

	_, err := f.svc.CreateTransfer(context.Background(), cmd("bad-1", "w1", "w2", 0))
	if !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("err = %v, want ErrInvalidInput", err)
	}
	if n := f.count(t, `SELECT count(*) FROM idempotency_records`); n != 0 {
		t.Fatalf("idempotency rows = %d, want 0", n)
	}
}

// runConcurrently runs fn(i) for i in [0, n) in parallel and waits for all of them.
func runConcurrently(n int, fn func(i int)) {
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			fn(i)
		}()
	}
	wg.Wait()
}

func TestConcurrentDebits_NeverOverdraw(t *testing.T) {
	f := setup(t, map[string]int64{"w1": 1000, "w2": 0})
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	const n = 20 // 20 x 100 against a balance of 1000: exactly 10 succeed
	type outcome struct {
		status int
		err    error
	}
	outcomes := make([]outcome, n)
	runConcurrently(n, func(i int) {
		res, err := f.svc.CreateTransfer(ctx, cmd(fmt.Sprintf("race-%d", i), "w1", "w2", 100))
		outcomes[i] = outcome{res.StatusCode, err}
	})

	processed, failed := 0, 0
	for _, o := range outcomes {
		if o.err != nil {
			t.Fatalf("unexpected error: %v", o.err)
		}
		switch o.status {
		case 201:
			processed++
		case 402:
			failed++
		default:
			t.Fatalf("unexpected status %d", o.status)
		}
	}
	if processed != 10 || failed != 10 {
		t.Fatalf("processed=%d failed=%d, want 10 and 10", processed, failed)
	}
	if got := f.balance(t, "w1"); got != 0 {
		t.Fatalf("w1 balance = %d, want 0", got)
	}
	if got := f.balance(t, "w2"); got != 1000 {
		t.Fatalf("w2 balance = %d, want 1000", got)
	}
	if n := f.count(t, `SELECT count(*) FROM ledger_entries`); n != 20 {
		t.Fatalf("ledger rows = %d, want 20 (10 transfers x 2)", n)
	}
}

func TestConcurrentDuplicates_ProcessedOnce(t *testing.T) {
	f := setup(t, map[string]int64{"w1": 1000, "w2": 0})
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	const n = 10
	ids := make([]int64, n)
	statuses := make([]int, n)
	errs := make([]error, n)
	runConcurrently(n, func(i int) {
		res, err := f.svc.CreateTransfer(ctx, cmd("same-key", "w1", "w2", 100))
		errs[i], statuses[i] = err, res.StatusCode
		if err == nil {
			var b responseBody
			_ = json.Unmarshal(res.Body, &b)
			ids[i] = b.TransferID
		}
	})

	for i := range n {
		if errs[i] != nil {
			t.Fatalf("request %d: %v", i, errs[i])
		}
		if statuses[i] != 201 || ids[i] != ids[0] {
			t.Fatalf("request %d: status=%d transfer=%d, want 201 transfer=%d", i, statuses[i], ids[i], ids[0])
		}
	}
	if n := f.count(t, `SELECT count(*) FROM transfers`); n != 1 {
		t.Fatalf("transfers = %d, want 1", n)
	}
	if got := f.balance(t, "w1"); got != 900 {
		t.Fatalf("w1 balance = %d, want 900", got)
	}
}

func TestOppositeDirectionTransfers_NoDeadlock(t *testing.T) {
	f := setup(t, map[string]int64{"w1": 1000, "w2": 1000})
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	const n = 40 // half A->B, half B->A: net zero, so both balances stay at 1000
	errs := make([]error, n)
	statuses := make([]int, n)
	runConcurrently(n, func(i int) {
		from, to := "w1", "w2"
		if i%2 == 1 {
			from, to = to, from
		}
		res, err := f.svc.CreateTransfer(ctx, cmd(fmt.Sprintf("cross-%d", i), from, to, 10))
		errs[i], statuses[i] = err, res.StatusCode
	})

	for i := range n {
		if errs[i] != nil {
			t.Fatalf("request %d failed (deadlock or error): %v", i, errs[i])
		}
		if statuses[i] != 201 {
			t.Fatalf("request %d status = %d, want 201", i, statuses[i])
		}
	}
	if w1, w2 := f.balance(t, "w1"), f.balance(t, "w2"); w1 != 1000 || w2 != 1000 {
		t.Fatalf("balances w1=%d w2=%d, want 1000 and 1000", w1, w2)
	}
}
