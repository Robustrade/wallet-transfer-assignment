package test

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"math"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"

	"wallet/entity"
	"wallet/features/idempotency"
	"wallet/features/transaction_runner"
)

const migrationPath = "../../../migration/001_init.sql"

func setup(t *testing.T) (*sql.DB, *transaction_runner.Service) {
	t.Helper()
	db, _ := setupDatabase(t)
	return db, transaction_runner.New(db)
}

func setupDatabase(t *testing.T) (*sql.DB, *pgx.ConnConfig) {
	t.Helper()

	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set TEST_DATABASE_URL to run PostgreSQL integration tests")
	}

	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}

	admin := stdlib.OpenDB(*cfg)
	t.Cleanup(func() {
		_ = admin.Close()
	})

	schema := fmt.Sprintf("wallet_test_%d", time.Now().UnixNano())
	if _, err = admin.Exec("CREATE SCHEMA " + schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := admin.Exec("DROP SCHEMA " + schema + " CASCADE"); err != nil {
			t.Error(err)
		}
	})

	cfg.RuntimeParams["search_path"] = schema
	db := stdlib.OpenDB(*cfg)
	t.Cleanup(func() {
		_ = db.Close()
	})

	migration, err := os.ReadFile(migrationPath)
	if err != nil {
		t.Fatal(err)
	}

	mustExec(t, db, string(migration))
	mustExec(t, db, "INSERT INTO wallets(id,balance) VALUES ('a',100),('b',0),('c',100)")
	return db, cfg
}

func mustExec(t *testing.T, db *sql.DB, query string) {
	t.Helper()
	if _, err := db.Exec(query); err != nil {
		t.Fatal(err)
	}
}

func assertCount(t *testing.T, db *sql.DB, query string, want int) {
	t.Helper()
	var got int
	if err := db.QueryRow(query).Scan(&got); err != nil || got != want {
		t.Fatalf("%s: got %d, want %d (err=%v)", query, got, want, err)
	}
}

func newTransferReq(key, fromID, toID string, amount int64) entity.TransferRequestInput {
	return entity.TransferRequestInput{
		IdempotencyKey: key,
		FromWalletId:   fromID,
		ToWalletId:     toID,
		Amount:         amount,
	}
}

func TestConcurrentTransfers(t *testing.T) {
	type expected struct {
		processed int
		failed    int
		conflicts int
		replays   int
		balances  [][3]int
	}

	// Every case starts with a=100, b=0, c=100 paise. Balance triples
	// are ordered (a, b, c). Multiple triples mean either order may win.
	cases := []struct {
		name     string
		requests [2]entity.TransferRequestInput
		want     expected
	}{
		{
			name:     "same key replays one transfer",
			requests: [2]entity.TransferRequestInput{newTransferReq("k1", "a", "b", 80), newTransferReq("k1", "a", "b", 80)},
			want:     expected{processed: 1, replays: 1, balances: [][3]int{{20, 80, 100}}},
		},
		{
			name:     "one winner when sender cannot fund both",
			requests: [2]entity.TransferRequestInput{newTransferReq("k1", "a", "b", 80), newTransferReq("k2", "a", "c", 80)},
			want:     expected{processed: 1, failed: 1, balances: [][3]int{{20, 80, 100}, {20, 0, 180}}},
		},
		{
			name:     "both debits succeed when sender can fund both",
			requests: [2]entity.TransferRequestInput{newTransferReq("k1", "a", "b", 40), newTransferReq("k2", "a", "c", 60)},
			want:     expected{processed: 2, balances: [][3]int{{0, 40, 160}}},
		},
		{
			name:     "shared recipient receives both credits",
			requests: [2]entity.TransferRequestInput{newTransferReq("k1", "a", "b", 80), newTransferReq("k2", "c", "b", 80)},
			want:     expected{processed: 2, balances: [][3]int{{20, 160, 20}}},
		},
		{
			name:     "opposite directions both complete",
			requests: [2]entity.TransferRequestInput{newTransferReq("k1", "a", "c", 80), newTransferReq("k2", "c", "a", 80)},
			want:     expected{processed: 2, balances: [][3]int{{100, 0, 100}}},
		},
		{
			name:     "same key with different payload conflicts",
			requests: [2]entity.TransferRequestInput{newTransferReq("k1", "a", "b", 80), newTransferReq("k1", "a", "c", 70)},
			want:     expected{processed: 1, conflicts: 1, balances: [][3]int{{20, 80, 100}, {30, 0, 170}}},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			database, service := setup(t)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()

			var wg sync.WaitGroup
			start := make(chan struct{})
			var results [2]entity.TransferMeta
			var errs [2]error

			for i, request := range tc.requests {
				wg.Add(1)
				go func(idx int, reqInput entity.TransferRequestInput) {
					defer wg.Done()
					<-start
					results[idx], errs[idx] = service.Create(ctx, reqInput)
				}(i, request)
			}

			close(start)
			wg.Wait()

			processedIDs := map[string]bool{}
			var failed, conflicts, replays int

			for i, result := range results {
				if errors.Is(errs[i], entity.ErrKeyConflict) {
					conflicts++
					continue
				}
				if errs[i] != nil || result.TransferId == "" {
					t.Fatalf("request %d: result=%+v err=%v", i, result, errs[i])
				}
				if result.Replayed {
					replays++
				}

				switch result.Status {
				case entity.TransferProcessed:
					processedIDs[result.TransferId] = true
				case entity.TransferFailed:
					if result.FailureCode != entity.InsufficientFunds {
						t.Fatalf("unexpected failure: %+v", result)
					}
					failed++
				default:
					t.Fatalf("unexpected outcome: %+v", result)
				}
			}

			if len(processedIDs) != tc.want.processed ||
				failed != tc.want.failed ||
				conflicts != tc.want.conflicts ||
				replays != tc.want.replays {
				t.Fatalf(
					"got processed=%d failed=%d conflicts=%d replays=%d; want %+v; results=%+v",
					len(processedIDs), failed, conflicts, replays, tc.want, results,
				)
			}

			var balances [3]int
			for i, id := range []string{"a", "b", "c"} {
				if err := database.QueryRow("SELECT balance FROM wallets WHERE id=$1", id).Scan(&balances[i]); err != nil {
					t.Fatal(err)
				}
			}
			if !slices.Contains(tc.want.balances, balances) {
				t.Fatalf("balances (a,b,c) = %v, want one of %v", balances, tc.want.balances)
			}

			assertCount(t, database, "SELECT count(*) FROM transfers WHERE status='PROCESSED'", tc.want.processed)
			assertCount(t, database, "SELECT count(*) FROM transfers WHERE status='FAILED'", tc.want.failed)
			assertCount(t, database, "SELECT count(*) FROM transfers WHERE status='PENDING'", 0)
			assertCount(t, database, "SELECT count(*) FROM idempotency_records", tc.want.processed+tc.want.failed)
			assertCount(t, database, "SELECT count(*) FROM ledger_entries", 2*tc.want.processed)
			assertPairs(t, database)
		})
	}
}

func TestRollbackAndRetry(t *testing.T) {
	db, s := setup(t)
	ctx := context.Background()
	r := newTransferReq("retry", "a", "b", 100)

	mustExec(t, db, "ALTER TABLE ledger_entries ADD CONSTRAINT inject_failure CHECK(entry_type <> 'CREDIT')")
	if _, err := s.Create(ctx, r); err == nil {
		t.Fatal("expected credit failure")
	}

	for _, table := range []string{"ledger_entries", "transfers", "idempotency_records"} {
		assertCount(t, db, "SELECT count(*) FROM "+table, 0)
	}
	assertCount(t, db, "SELECT balance FROM wallets WHERE id='a'", 100)
	assertCount(t, db, "SELECT balance FROM wallets WHERE id='b'", 0)

	mustExec(t, db, "ALTER TABLE ledger_entries DROP CONSTRAINT inject_failure")

	m, err := s.Create(ctx, r)
	if err != nil || m.Status != entity.TransferProcessed {
		t.Fatalf("first create: meta=%+v err=%v", m, err)
	}

	again, err := transaction_runner.New(db).Create(ctx, r)
	if err != nil || !again.Replayed || again.TransferId != m.TransferId {
		t.Fatalf("replay create: meta=%+v err=%v", again, err)
	}

	assertCount(t, db, "SELECT balance_after_paise FROM ledger_entries WHERE entry_type='CREDIT'", 100)
	assertPairs(t, db)
}

func TestFailedReplayAfterTopUp(t *testing.T) {
	db, s := setup(t)
	ctx := context.Background()
	r := newTransferReq("k", "b", "a", 20)

	m, err := s.Create(ctx, r)
	if err != nil || m.FailureCode != entity.InsufficientFunds {
		t.Fatalf("expected insufficient funds: meta=%+v err=%v", m, err)
	}

	mustExec(t, db, "UPDATE wallets SET balance=50 WHERE id='b'")

	again, err := s.Create(ctx, r)
	if err != nil || m.TransferId != again.TransferId || !again.Replayed || again.Status != entity.TransferFailed {
		t.Fatalf("expected failed replay: meta=%+v err=%v", again, err)
	}

	assertCount(t, db, "SELECT count(*) FROM ledger_entries", 0)

	for _, key := range []string{"new1", "new2"} {
		r.IdempotencyKey = key
		m, err = s.Create(ctx, r)
		if err != nil || m.Status != entity.TransferProcessed {
			t.Fatalf("key %s: meta=%+v err=%v", key, m, err)
		}
	}

	assertPairs(t, db)
}

// assertPairs checks each transfer ID independently, including IDs with zero entries.
func assertPairs(t *testing.T, database *sql.DB) {
	t.Helper()
	const query = `
       SELECT count(*) FROM (
          SELECT t.id
          FROM transfers t
          LEFT JOIN ledger_entries e ON e.transfer_id = t.id
          GROUP BY t.id
          HAVING (
             t.status = 'PROCESSED' AND (
                count(e.id) <> 2 OR
                count(*) FILTER (WHERE entry_type = 'DEBIT' AND e.wallet_id = t.from_wallet_id AND e.amount_paise = t.amount) <> 1 OR
                count(*) FILTER (WHERE entry_type = 'CREDIT' AND e.wallet_id = t.to_wallet_id AND e.amount_paise = t.amount) <> 1
             )
          ) OR (
             t.status <> 'PROCESSED' AND count(e.id) <> 0
          )
       ) invalid`
	assertCount(t, database, query, 0)
}

// commitFaultConnector lets PostgreSQL commit, then drops the acknowledgement at the driver boundary.
type commitFaultConnector struct {
	driver.Connector
	fired atomic.Bool
}

func (c *commitFaultConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.Connector.Connect(ctx)
	if err != nil {
		return nil, err
	}
	return &commitFaultConn{Conn: conn, fired: &c.fired}, nil
}

type commitFaultConn struct {
	driver.Conn
	fired *atomic.Bool
}

func (c *commitFaultConn) BeginTx(ctx context.Context, options driver.TxOptions) (driver.Tx, error) {
	tx, err := c.Conn.(driver.ConnBeginTx).BeginTx(ctx, options)
	if err != nil {
		return nil, err
	}
	return &commitFaultTx{Tx: tx, fired: c.fired}, nil
}

type commitFaultTx struct {
	driver.Tx
	fired *atomic.Bool
}

func (t *commitFaultTx) Commit() error {
	if err := t.Tx.Commit(); err != nil {
		return err
	}
	if t.fired.CompareAndSwap(false, true) {
		return errors.New("simulated lost commit acknowledgement")
	}
	return nil
}

func TestCreateReplaysAfterLostCommitAcknowledgement(t *testing.T) {
	database, cfg := setupDatabase(t)
	connector := &commitFaultConnector{Connector: stdlib.GetConnector(*cfg)}
	faultyDB := sql.OpenDB(connector)
	defer func() {
		_ = faultyDB.Close()
	}()

	service := transaction_runner.New(faultyDB)
	request := newTransferReq("lost", "a", "b", 40)

	result, err := service.Create(context.Background(), request)
	if !errors.Is(err, entity.ErrUnavailable) || result != (entity.TransferMeta{}) {
		t.Fatalf("unknown outcome: result=%+v err=%v", result, err)
	}

	var committedID string
	if err := database.QueryRow("SELECT id FROM transfers WHERE status='PROCESSED'").Scan(&committedID); err != nil {
		t.Fatal(err)
	}

	replay, err := service.Create(context.Background(), request)
	if err != nil || !replay.Replayed || replay.TransferId != committedID || replay.Status != entity.TransferProcessed {
		t.Fatalf("did not replay %s: meta=%+v err=%v", committedID, replay, err)
	}

	assertCount(t, database, "SELECT count(*) FROM transfers", 1)
	assertCount(t, database, "SELECT count(*) FROM idempotency_records", 1)
	assertCount(t, database, "SELECT balance FROM wallets WHERE id='a'", 60)
	assertCount(t, database, "SELECT balance FROM wallets WHERE id='b'", 40)
	assertPairs(t, database)
}

func TestCreateRequestRejectionsLeaveBalancesAndLedgerUnchanged(t *testing.T) {
	database, service := setup(t)
	ctx := context.Background()

	initial, err := service.Create(ctx, newTransferReq("original", "a", "b", 20))
	if err != nil || initial.Status != entity.TransferProcessed {
		t.Fatalf("initial result: meta=%+v err=%v", initial, err)
	}

	cases := []struct {
		name    string
		request entity.TransferRequestInput
		want    error
	}{
		{"empty key", newTransferReq("", "a", "b", 1), entity.ErrInvalidRequest},
		{"blank key", newTransferReq(" ", "a", "b", 1), entity.ErrInvalidRequest},
		{"oversized key", newTransferReq(strings.Repeat("k", 201), "a", "b", 1), entity.ErrInvalidRequest},
		{"zero byte in key", newTransferReq("bad\x00key", "a", "b", 1), entity.ErrInvalidRequest},
		{"blank sender", newTransferReq("bad", " ", "b", 1), entity.ErrInvalidRequest},
		{"blank recipient", newTransferReq("bad", "a", " ", 1), entity.ErrInvalidRequest},
		{"self transfer", newTransferReq("bad", "a", "a", 1), entity.ErrInvalidRequest},
		{"zero amount", newTransferReq("bad", "a", "b", 0), entity.ErrInvalidRequest},
		{"negative amount", newTransferReq("bad", "a", "b", -1), entity.ErrInvalidRequest},
		{"minimum amount", newTransferReq("bad", "a", "b", math.MinInt64), entity.ErrInvalidRequest},
		{"missing sender", newTransferReq("missing", "missing", "b", 1), entity.ErrWalletMissing},
		{"missing recipient", newTransferReq("missing", "a", "missing", 1), entity.ErrWalletMissing},
		{"changed amount", newTransferReq("original", "a", "b", 21), entity.ErrKeyConflict},
		{"changed sender", newTransferReq("original", "c", "b", 20), entity.ErrKeyConflict},
		{"changed recipient", newTransferReq("original", "a", "c", 20), entity.ErrKeyConflict},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			result, err := service.Create(ctx, tc.request)
			if !errors.Is(err, tc.want) || result != (entity.TransferMeta{}) {
				t.Fatalf("got result=%+v err=%v, want %v", result, err, tc.want)
			}

			assertCount(t, database, "SELECT balance FROM wallets WHERE id='a'", 80)
			assertCount(t, database, "SELECT balance FROM wallets WHERE id='b'", 20)
			assertCount(t, database, "SELECT balance FROM wallets WHERE id='c'", 100)
			assertCount(t, database, "SELECT count(*) FROM transfers", 1)
			assertCount(t, database, "SELECT count(*) FROM idempotency_records", 1)
			assertPairs(t, database)
		})
	}
}

func TestCreateOverflowRollsBackKey(t *testing.T) {
	database, service := setup(t)
	ctx := context.Background()

	mustExec(t, database, fmt.Sprintf("UPDATE wallets SET balance=%d WHERE id='b'", math.MaxInt64))

	request := newTransferReq("overflow", "a", "b", 1)
	if _, err := service.Create(ctx, request); !errors.Is(err, entity.ErrBalanceOverflow) {
		t.Fatalf("expected balance overflow, got %v", err)
	}

	assertCount(t, database, "SELECT balance FROM wallets WHERE id='a'", 100)
	assertCount(t, database, fmt.Sprintf("SELECT count(*) FROM wallets WHERE id='b' AND balance=%d", math.MaxInt64), 1)

	for _, table := range []string{"transfers", "ledger_entries", "idempotency_records"} {
		assertCount(t, database, "SELECT count(*) FROM "+table, 0)
	}

	mustExec(t, database, "UPDATE wallets SET balance=0 WHERE id='b'")

	result, err := service.Create(ctx, request)
	if err != nil || result.Status != entity.TransferProcessed || result.Replayed {
		t.Fatalf("retry: result=%+v err=%v", result, err)
	}

	assertPairs(t, database)
}

func TestCreateWithCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	database := sql.OpenDB(&commitFaultConnector{})
	defer func() {
		_ = database.Close()
	}()

	result, err := transaction_runner.New(database).Create(ctx, newTransferReq("k", "a", "b", 10))
	if !errors.Is(err, entity.ErrUnavailable) || !errors.Is(err, context.Canceled) || result != (entity.TransferMeta{}) {
		t.Fatalf("got result=%+v err=%v", result, err)
	}
}

func TestWaitingSameKeyRequestTakesOverAfterRollback(t *testing.T) {
	database, service := setup(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Simulate request A after it has claimed the key, while it still owns
	// the open transaction. The migration defers the transfer foreign key.
	first, err := database.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Rollback()

	var firstPID int
	if err := first.QueryRowContext(ctx, "SELECT pg_backend_pid()").Scan(&firstPID); err != nil {
		t.Fatal(err)
	}
	request := newTransferReq("takeover", "a", "b", 80)
	_, err = first.ExecContext(ctx, `
		INSERT INTO idempotency_records (key, transfer_id, request_signature)
		VALUES ($1, $2, $3)`, request.IdempotencyKey, "rolled-back-transfer", idempotency.Signature(request))
	if err != nil {
		t.Fatal(err)
	}

	type outcome struct {
		meta entity.TransferMeta
		err  error
	}
	done := make(chan outcome, 1)
	go func() {
		defer close(done)
		meta, err := service.Create(ctx, request)
		done <- outcome{meta, err}
	}()
	// On an assertion failure, release A and join B before schema cleanup.
	defer func() {
		cancel()
		_ = first.Rollback()
		for range done {
		}
	}()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		var waiting bool
		err := database.QueryRowContext(ctx, `
			SELECT EXISTS (
				SELECT 1 FROM pg_stat_activity
				WHERE $1 = ANY(pg_blocking_pids(pid))
				  AND query ILIKE '%INSERT INTO idempotency_records%'
			)`, firstPID).Scan(&waiting)
		if err != nil {
			t.Fatalf("observe second request waiting on the claim: %v", err)
		}
		if waiting {
			break
		}
		select {
		case early := <-done:
			t.Fatalf("second request returned before the first rolled back: %+v, %v", early.meta, early.err)
		case <-ctx.Done():
			t.Fatalf("second request never blocked on the first key claim: %v", ctx.Err())
		case <-ticker.C:
		}
	}

	if err := first.Rollback(); err != nil {
		t.Fatal(err)
	}
	select {
	case result := <-done:
		if result.err != nil || result.meta.Status != entity.TransferProcessed ||
			result.meta.Replayed || result.meta.TransferId == "" || result.meta.TransferId == "rolled-back-transfer" {
			t.Fatalf("expected a newly processed transfer: %+v, %v", result.meta, result.err)
		}
		var claimedID string
		if err := database.QueryRowContext(ctx,
			"SELECT transfer_id FROM idempotency_records WHERE key=$1", request.IdempotencyKey,
		).Scan(&claimedID); err != nil || claimedID != result.meta.TransferId {
			t.Fatalf("claim belongs to %q, want %q: %v", claimedID, result.meta.TransferId, err)
		}
	case <-ctx.Done():
		t.Fatalf("second request did not complete after rollback: %v", ctx.Err())
	}

	assertCount(t, database, "SELECT balance FROM wallets WHERE id='a'", 20)
	assertCount(t, database, "SELECT balance FROM wallets WHERE id='b'", 80)
	assertCount(t, database, "SELECT count(*) FROM transfers WHERE status='PROCESSED'", 1)
	assertCount(t, database, "SELECT count(*) FROM transfers", 1)
	assertCount(t, database, "SELECT count(*) FROM idempotency_records", 1)
	assertCount(t, database, "SELECT count(*) FROM ledger_entries", 2)
	assertPairs(t, database)
}
