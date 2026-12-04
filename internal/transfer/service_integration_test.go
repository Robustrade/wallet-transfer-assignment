//go:build integration

package transfer_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/RahulN12/wallet-transfer-assignment/internal/domain"
	"github.com/RahulN12/wallet-transfer-assignment/internal/httpapi"
	"github.com/RahulN12/wallet-transfer-assignment/internal/postgres"
	"github.com/RahulN12/wallet-transfer-assignment/internal/transfer"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

func setup(t *testing.T) (*transfer.Service, *pgxpool.Pool) {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Fatal("TEST_DATABASE_URL is required with -tags=integration (use a disposable database)")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	admin, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("test_%d", time.Now().UnixNano())
	if _, err = admin.Exec(ctx, "CREATE SCHEMA "+pgx.Identifier{schema}.Sanitize()); err != nil {
		admin.Close()
		t.Fatal(err)
	}
	config, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	config.MaxConns = 20
	config.ConnConfig.RuntimeParams["search_path"] = schema
	config.ConnConfig.RuntimeParams["statement_timeout"] = "10000"
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		pool.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := admin.Exec(ctx, "DROP SCHEMA "+pgx.Identifier{schema}.Sanitize()+" CASCADE"); err != nil {
			t.Errorf("cleanup: %v", err)
		}
		admin.Close()
	})
	files, err := filepath.Glob(filepath.Join("..", "..", "migrations", "[0-9]*.sql"))
	if err != nil || len(files) == 0 {
		t.Fatalf("migration files: %v", err)
	}
	for _, file := range files {
		sql, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = pool.Exec(ctx, string(sql)); err != nil {
			t.Fatalf("apply %s: %v", file, err)
		}
	}

	exec(t, pool, `INSERT INTO wallets(id,opening_balance,balance) VALUES ('a',100,100),('b',0,0),('c',100,100),('max',$1,$1)`, int64(math.MaxInt64))
	return &transfer.Service{Store: &postgres.Store{Pool: pool}}, pool
}

func exec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := pool.Exec(ctx, sql, args...); err != nil {
		t.Fatal(err)
	}
}
func count(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) int64 {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var n int64
	if err := pool.QueryRow(ctx, sql, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}
func request(key string) domain.Request {
	return domain.Request{Key: key, From: "a", To: "b", Amount: 10}
}
func create(t *testing.T, s *transfer.Service, r domain.Request) domain.Result {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	result, err := s.Create(ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	return result
}
func invariants(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	if n := count(t, pool, `SELECT count(*) FROM wallets w WHERE balance::numeric <> opening_balance::numeric +
 COALESCE((SELECT sum(CASE WHEN type='CREDIT' THEN amount::numeric ELSE -amount::numeric END) FROM ledger_entries l WHERE l.wallet_id=w.id),0)`); n != 0 {
		t.Fatalf("%d wallets fail reconciliation", n)
	}
	if n := count(t, pool, `SELECT count(*) FROM transfers t WHERE status='PENDING' OR
 (status='PROCESSED' AND (SELECT count(*) FROM ledger_entries l WHERE l.transfer_id=t.id AND l.amount=t.amount AND
 ((l.type='DEBIT' AND l.wallet_id=t.from_wallet_id) OR (l.type='CREDIT' AND l.wallet_id=t.to_wallet_id)))<>2) OR
 (status='FAILED' AND EXISTS(SELECT 1 FROM ledger_entries l WHERE l.transfer_id=t.id))`); n != 0 {
		t.Fatalf("%d transfers violate ledger invariants", n)
	}
}

func TestSuccessfulTransferAndDurableReplay(t *testing.T) {
	s, pool := setup(t)
	r := request("success")
	first := create(t, s, r)
	if first.Status != 201 {
		t.Fatalf("%d: %s", first.Status, first.Body)
	}
	var response domain.Response
	if err := json.Unmarshal(first.Body, &response); err != nil {
		t.Fatal(err)
	}
	if response.TransferID == "" || response.Status != "PROCESSED" || response.Amount != 10 || response.From != "a" || response.To != "b" {
		t.Fatalf("%+v", response)
	}
	// A new service/pool represents a restart; discard the first response and retry.
	cfg := pool.Config()
	fresh, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer fresh.Close()
	replay := create(t, &transfer.Service{Store: &postgres.Store{Pool: fresh}}, r)
	if replay.Status != first.Status || !bytes.Equal(first.Body, replay.Body) {
		t.Fatal("replay changed response")
	}
	if count(t, pool, "SELECT balance FROM wallets WHERE id='a'") != 90 || count(t, pool, "SELECT balance FROM wallets WHERE id='b'") != 10 {
		t.Fatal("wrong balances")
	}
	if count(t, pool, "SELECT count(*) FROM transfers") != 1 || count(t, pool, "SELECT count(*) FROM ledger_entries") != 2 {
		t.Fatal("duplicate effects")
	}
	invariants(t, pool)
}

func TestBusinessFailuresAreReplayable(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*domain.Request)
		status int
		code   string
	}{
		{"insufficient", func(r *domain.Request) { r.Amount = 101 }, 422, "insufficient_funds"},
		{"missing source", func(r *domain.Request) { r.From = "missing" }, 404, "wallet_not_found"},
		{"missing destination", func(r *domain.Request) { r.To = "missing" }, 404, "wallet_not_found"},
		{"overflow", func(r *domain.Request) { r.To = "max" }, 422, "balance_overflow"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, pool := setup(t)
			r := request(tc.name)
			tc.change(&r)
			first := create(t, s, r)
			var body domain.Response
			if err := json.Unmarshal(first.Body, &body); err != nil {
				t.Fatal(err)
			}
			if first.Status != tc.status || body.Status != "FAILED" || body.Error == nil || body.Error.Code != tc.code {
				t.Fatalf("%d %s", first.Status, first.Body)
			}
			// A rejected attempt stays rejected even after funds become sufficient.
			exec(t, pool, "UPDATE wallets SET balance=200,opening_balance=200 WHERE id='a'")
			replay := create(t, s, r)
			if first.Status != replay.Status || !bytes.Equal(first.Body, replay.Body) {
				t.Fatal("business failure not replayed")
			}
			if count(t, pool, "SELECT count(*) FROM ledger_entries") != 0 || count(t, pool, "SELECT count(*) FROM transfers WHERE status='FAILED'") != 1 {
				t.Fatal("failure had effects")
			}
			invariants(t, pool)
		})
	}
}

func TestConflictingPayloads(t *testing.T) {
	s, pool := setup(t)
	r := request("conflict")
	create(t, s, r)
	for _, change := range []func(*domain.Request){func(r *domain.Request) { r.From = "c" }, func(r *domain.Request) { r.To = "c" }, func(r *domain.Request) { r.Amount++ }} {
		changed := r
		change(&changed)
		_, err := s.Create(context.Background(), changed)
		if err != domain.ErrConflict {
			t.Fatalf("wanted conflict, got %v", err)
		}
	}
	invariants(t, pool)
}

func concurrent(t *testing.T, s *transfer.Service, requests []domain.Request) []domain.Result {
	t.Helper()
	start := make(chan struct{})
	var wg sync.WaitGroup
	results := make([]domain.Result, len(requests))
	errs := make([]error, len(requests))
	for i, r := range requests {
		wg.Add(1)
		go func(i int, r domain.Request) {
			defer wg.Done()
			<-start
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			results[i], errs[i] = s.Create(ctx, r)
		}(i, r)
	}
	close(start)
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	return results
}

func TestConcurrentDuplicates(t *testing.T) {
	s, pool := setup(t)
	requests := make([]domain.Request, 24)
	for i := range requests {
		requests[i] = request("same")
	}
	results := concurrent(t, s, requests)
	for _, r := range results {
		if r.Status != 201 || !bytes.Equal(r.Body, results[0].Body) {
			t.Fatal("duplicate result differs")
		}
	}
	if count(t, pool, "SELECT count(*) FROM transfers") != 1 || count(t, pool, "SELECT balance FROM wallets WHERE id='a'") != 90 {
		t.Fatal("duplicate debit")
	}
	invariants(t, pool)
}

func TestConcurrentOverspending(t *testing.T) {
	s, pool := setup(t)
	requests := make([]domain.Request, 20)
	for i := range requests {
		requests[i] = request(fmt.Sprintf("spend-%d", i))
		requests[i].Amount = 15
	}
	results := concurrent(t, s, requests)
	success := 0
	for _, r := range results {
		if r.Status == 201 {
			success++
		} else if r.Status != 422 {
			t.Fatalf("unexpected status %d", r.Status)
		}
	}
	if success != 6 || count(t, pool, "SELECT balance FROM wallets WHERE id='a'") != 10 || count(t, pool, "SELECT balance FROM wallets WHERE id='b'") != 90 {
		t.Fatalf("overspending: %d successes", success)
	}
	invariants(t, pool)
}

func TestOpposingTransfers(t *testing.T) {
	s, pool := setup(t)
	requests := make([]domain.Request, 20)
	for i := range requests {
		requests[i] = domain.Request{Key: fmt.Sprintf("opposing-%d", i), From: "a", To: "c", Amount: 1}
		if i%2 != 0 {
			requests[i].From, requests[i].To = "c", "a"
		}
	}
	for _, result := range concurrent(t, s, requests) {
		if result.Status != 201 {
			t.Fatalf("status %d", result.Status)
		}
	}
	if count(t, pool, "SELECT balance FROM wallets WHERE id='a'") != 100 || count(t, pool, "SELECT balance FROM wallets WHERE id='c'") != 100 {
		t.Fatal("lost funds")
	}
	invariants(t, pool)
}

func TestConcurrentPayloadConflict(t *testing.T) {
	s, pool := setup(t)
	start := make(chan struct{})
	var wg sync.WaitGroup
	results := make([]domain.Result, 2)
	errs := make([]error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			r := request("collision")
			r.Amount += int64(i)
			results[i], errs[i] = s.Create(context.Background(), r)
		}(i)
	}
	close(start)
	wg.Wait()
	success, conflict := 0, 0
	for i, err := range errs {
		if err == domain.ErrConflict {
			conflict++
		} else if err != nil {
			t.Fatal(err)
		} else if results[i].Status == 201 {
			success++
		}
	}
	if success != 1 || conflict != 1 || count(t, pool, "SELECT count(*) FROM transfers") != 1 {
		t.Fatalf("success %d conflict %d", success, conflict)
	}
	invariants(t, pool)
}

func TestRollbackAfterBalanceWrites(t *testing.T) {
	s, pool := setup(t)
	exec(t, pool, `CREATE FUNCTION inject_fault() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'injected ledger failure'; END $$;
 CREATE TRIGGER injected_fault BEFORE INSERT ON ledger_entries FOR EACH ROW EXECUTE FUNCTION inject_fault()`)
	if _, err := s.Create(context.Background(), request("fault")); err == nil {
		t.Fatal("expected injected error")
	}
	for _, table := range []string{"transfers", "ledger_entries", "idempotency_records"} {
		if count(t, pool, "SELECT count(*) FROM "+table) != 0 {
			t.Fatalf("partial write in %s", table)
		}
	}
	if count(t, pool, "SELECT balance FROM wallets WHERE id='a'") != 100 || count(t, pool, "SELECT balance FROM wallets WHERE id='b'") != 0 {
		t.Fatal("balances were not rolled back")
	}
	exec(t, pool, "DROP TRIGGER injected_fault ON ledger_entries")
	if create(t, s, request("fault")).Status != 201 {
		t.Fatal("rolled-back key could not be retried")
	}
	invariants(t, pool)
}

func TestCancellationReleasesClaim(t *testing.T) {
	s, pool := setup(t)
	tx, err := pool.Begin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if _, err = tx.Exec(context.Background(), "SELECT id FROM wallets WHERE id='a' FOR UPDATE"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, err = s.Create(ctx, request("cancel")); err == nil {
		t.Fatal("expected cancellation")
	}
	if err = tx.Rollback(context.Background()); err != nil {
		t.Fatal(err)
	}
	if count(t, pool, "SELECT count(*) FROM idempotency_records") != 0 {
		t.Fatal("claim survived cancellation")
	}
	if create(t, s, request("cancel")).Status != 201 {
		t.Fatal("retry failed")
	}
	invariants(t, pool)
}

func TestHTTPWithRealDatabase(t *testing.T) {
	s, pool := setup(t)
	server := httptest.NewServer(httpapi.New(s, slog.New(slog.NewTextHandler(io.Discard, nil))))
	defer server.Close()
	client := &http.Client{Timeout: 5 * time.Second}
	send := func(body string) (int, []byte) {
		t.Helper()
		resp, err := client.Post(server.URL+"/transfers", "application/json", bytes.NewBufferString(body))
		if err != nil {
			t.Fatal(err)
		}
		defer func() {
			if err := resp.Body.Close(); err != nil {
				t.Errorf("close response body: %v", err)
			}
		}()
		data, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, data
	}
	original := `{"idempotencyKey":"http","fromWalletId":"a","toWalletId":"b","amount":10}`
	code, body := send(original)
	if code != 201 {
		t.Fatalf("%d %s", code, body)
	}
	replayCode, replay := send(`{ "amount": 10, "toWalletId":"b", "fromWalletId":"a", "idempotencyKey":"http" }`)
	if replayCode != code || !bytes.Equal(body, replay) {
		t.Fatal("HTTP replay differs")
	}
	if code, _ = send(`{"idempotencyKey":"http","fromWalletId":"a","toWalletId":"b","amount":11}`); code != 409 {
		t.Fatal("missing conflict")
	}
	if code, _ = send(`{"idempotencyKey":"bad","fromWalletId":"a","toWalletId":"a","amount":10}`); code != 400 {
		t.Fatal("invalid request accepted")
	}
	if count(t, pool, "SELECT count(*) FROM idempotency_records WHERE key='bad'") != 0 {
		t.Fatal("validation claimed key")
	}
	invariants(t, pool)
}

func TestDatabaseRejectsInvalidTerminalRecords(t *testing.T) {
	_, pool := setup(t)
	for _, tc := range []struct{ name, sql string }{
		{"pending commit", `INSERT INTO transfers VALUES('00000000-0000-4000-8000-000000000001','a','b',10,'PENDING',NULL,now())`},
		{"processed without ledger", `INSERT INTO transfers VALUES('00000000-0000-4000-8000-000000000001','a','b',10,'PROCESSED',NULL,now())`},
		{"incomplete claim", `INSERT INTO idempotency_records(key,from_wallet_id,to_wallet_id,amount) VALUES('incomplete','a','b',10)`},
		{"one ledger entry", `INSERT INTO transfers VALUES('00000000-0000-4000-8000-000000000001','a','b',10,'PROCESSED',NULL,now()); INSERT INTO ledger_entries(transfer_id,wallet_id,type,amount) VALUES('00000000-0000-4000-8000-000000000001','a','DEBIT',10)`},
		{"mismatched amount", `INSERT INTO transfers VALUES('00000000-0000-4000-8000-000000000001','a','b',10,'PROCESSED',NULL,now()); INSERT INTO ledger_entries(transfer_id,wallet_id,type,amount) VALUES('00000000-0000-4000-8000-000000000001','a','DEBIT',10),('00000000-0000-4000-8000-000000000001','b','CREDIT',9)`},
		{"wrong destination", `INSERT INTO transfers VALUES('00000000-0000-4000-8000-000000000001','a','b',10,'PROCESSED',NULL,now()); INSERT INTO ledger_entries(transfer_id,wallet_id,type,amount) VALUES('00000000-0000-4000-8000-000000000001','a','DEBIT',10),('00000000-0000-4000-8000-000000000001','c','CREDIT',10)`},
		{"failed with entries", `INSERT INTO transfers VALUES('00000000-0000-4000-8000-000000000001','a','b',10,'FAILED','insufficient_funds',now()); INSERT INTO ledger_entries(transfer_id,wallet_id,type,amount) VALUES('00000000-0000-4000-8000-000000000001','a','DEBIT',10)`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tx, err := pool.Begin(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback(context.Background()) }()
			if _, err = tx.Exec(context.Background(), tc.sql); err != nil {
				t.Fatal(err)
			}
			if err = tx.Commit(context.Background()); err == nil {
				t.Fatal("database accepted invalid terminal state")
			}
		})
	}
}

func TestTerminalHistoryIsImmutable(t *testing.T) {
	s, pool := setup(t)
	create(t, s, request("immutable"))
	for _, sql := range []string{
		"UPDATE transfers SET status='FAILED',failure_code='oops'", "DELETE FROM transfers",
		"UPDATE transfers SET created_at=created_at+interval '1 second'",
		"UPDATE ledger_entries SET id=DEFAULT", "UPDATE ledger_entries SET amount=1", "DELETE FROM ledger_entries",
		"DELETE FROM idempotency_records", "UPDATE idempotency_records SET response_status=422",
		"UPDATE idempotency_records SET response_body='changed'::bytea",
	} {
		t.Run(sql, func(t *testing.T) {
			tx, err := pool.Begin(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback(context.Background()) }()
			_, err = tx.Exec(context.Background(), sql)
			requireSQLState(t, err, "23514")
		})
	}
	invariants(t, pool)
}

func TestCommitFailureRollsBackAllEffects(t *testing.T) {
	s, pool := setup(t)
	exec(t, pool, `CREATE FUNCTION reject_commit() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'injected commit failure'; END $$;
 CREATE CONSTRAINT TRIGGER injected_commit AFTER INSERT ON idempotency_records DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION reject_commit()`)
	if _, err := s.Create(context.Background(), request("commit-failure")); err == nil {
		t.Fatal("expected commit failure")
	}
	if count(t, pool, "SELECT count(*) FROM transfers") != 0 || count(t, pool, "SELECT count(*) FROM ledger_entries") != 0 || count(t, pool, "SELECT count(*) FROM idempotency_records") != 0 || count(t, pool, "SELECT balance FROM wallets WHERE id='a'") != 100 {
		t.Fatal("commit failure left partial effects")
	}
	exec(t, pool, "DROP TRIGGER injected_commit ON idempotency_records")
	if create(t, s, request("commit-failure")).Status != 201 {
		t.Fatal("retry failed")
	}
	invariants(t, pool)
}

func TestLockTimeoutIsRetryable(t *testing.T) {
	s, pool := setup(t)
	tx, err := pool.Begin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if _, err = tx.Exec(context.Background(), "SELECT id FROM wallets WHERE id='a' FOR UPDATE"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err = s.Create(ctx, request("timeout"))
	requireSQLState(t, err, "55P03")
	if !postgres.Temporary(err) {
		t.Fatalf("lock timeout was not retryable: %v", err)
	}
	if count(t, pool, "SELECT count(*) FROM idempotency_records") != 0 {
		t.Fatal("key remained claimed")
	}
	if err = tx.Rollback(context.Background()); err != nil {
		t.Fatal(err)
	}
	if create(t, s, request("timeout")).Status != 201 {
		t.Fatal("retry failed")
	}
	invariants(t, pool)
}

func TestServiceRejectsInvalidRequestBeforePersistence(t *testing.T) {
	s, pool := setup(t)
	r := request("invalid")
	r.Amount = 0
	if _, err := s.Create(context.Background(), r); err == nil {
		t.Fatal("service accepted zero amount")
	}
	if count(t, pool, "SELECT count(*) FROM idempotency_records") != 0 {
		t.Fatal("invalid input reserved key")
	}
}

func TestMaximumInt64Transfer(t *testing.T) {
	s, pool := setup(t)
	result := create(t, s, domain.Request{Key: "maximum", From: "max", To: "b", Amount: math.MaxInt64})
	if result.Status != 201 || count(t, pool, "SELECT balance FROM wallets WHERE id='max'") != 0 || count(t, pool, "SELECT balance FROM wallets WHERE id='b'") != math.MaxInt64 {
		t.Fatal("int64 boundary transfer failed")
	}
	invariants(t, pool)
}

func requireSQLState(t *testing.T, err error, code string) {
	t.Helper()
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != code {
		t.Fatalf("expected SQLSTATE %s, got %v", code, err)
	}
}

func TestDatabaseRejectsLocalInvariantViolations(t *testing.T) {
	s, pool := setup(t)
	create(t, s, request("constraints"))
	for _, tc := range []struct{ name, sql, code string }{
		{"negative balance", "UPDATE wallets SET balance=-1 WHERE id='a'", "23514"},
		{"negative opening", "UPDATE wallets SET opening_balance=-1 WHERE id='a'", "23514"},
		{"duplicate entry", "INSERT INTO ledger_entries(transfer_id,wallet_id,type,amount) SELECT id,'a','DEBIT',10 FROM transfers", "23505"},
		{"orphan entry", "INSERT INTO ledger_entries(transfer_id,wallet_id,type,amount) VALUES('00000000-0000-4000-8000-000000000099','a','DEBIT',10)", "23503"},
		{"zero amount", "INSERT INTO transfers(id,from_wallet_id,to_wallet_id,amount,status) VALUES('00000000-0000-4000-8000-000000000099','a','b',0,'PENDING')", "23514"},
		{"self transfer", "INSERT INTO transfers(id,from_wallet_id,to_wallet_id,amount,status) VALUES('00000000-0000-4000-8000-000000000099','a','a',10,'PENDING')", "23514"},
		{"unknown state", "INSERT INTO transfers(id,from_wallet_id,to_wallet_id,amount,status) VALUES('00000000-0000-4000-8000-000000000099','a','b',10,'UNKNOWN')", "23514"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tx, err := pool.Begin(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback(context.Background()) }()
			// Never COMMIT: the intended immediate constraint must reject Exec itself.
			_, err = tx.Exec(context.Background(), tc.sql)
			requireSQLState(t, err, tc.code)
		})
	}
	invariants(t, pool)
}

func TestDevelopmentSeedNeverResetsBalances(t *testing.T) {
	s, pool := setup(t)
	seed, err := os.ReadFile("../../migrations/seed.sql")
	if err != nil {
		t.Fatal(err)
	}
	exec(t, pool, string(seed))
	exec(t, pool, string(seed))
	result := create(t, s, domain.Request{Key: "seed-test", From: "wallet_1", To: "wallet_2", Amount: 100})
	if result.Status != 201 {
		t.Fatal("seeded transfer failed")
	}
	exec(t, pool, string(seed))
	if count(t, pool, "SELECT balance FROM wallets WHERE id='wallet_1'") != 9900 || count(t, pool, "SELECT balance FROM wallets WHERE id='wallet_2'") != 5100 {
		t.Fatal("seed reset transferred balances")
	}
	invariants(t, pool)
}

func TestMalformedUnicodeCannotReserveKey(t *testing.T) {
	s, pool := setup(t)
	server := httptest.NewServer(httpapi.New(s, slog.New(slog.NewTextHandler(io.Discard, nil))))
	defer server.Close()
	client := &http.Client{Timeout: 5 * time.Second}
	send := func(key string) (int, []byte) {
		t.Helper()
		body := `{"idempotencyKey":"` + key + `","fromWalletId":"a","toWalletId":"b","amount":10}`
		resp, err := client.Post(server.URL+"/transfers", "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		defer func() {
			if err := resp.Body.Close(); err != nil {
				t.Errorf("close body: %v", err)
			}
		}()
		data, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, data
	}
	for _, key := range []string{`\ud800`, `\ud801`, `\udc00`, string([]byte{0xff})} {
		if status, body := send(key); status != 400 {
			t.Fatalf("malformed key accepted: %d %s", status, body)
		}
	}
	if count(t, pool, "SELECT count(*) FROM idempotency_records") != 0 || count(t, pool, "SELECT count(*) FROM transfers") != 0 || count(t, pool, "SELECT balance FROM wallets WHERE id='a'") != 100 {
		t.Fatal("malformed Unicode had database effects")
	}
	// A genuine replacement character is valid and must not collide with rejected input.
	status, body := send(`\ufffd`)
	if status != 201 {
		t.Fatalf("valid replacement rune rejected: %d %s", status, body)
	}
	replayStatus, replayBody := send("�")
	if replayStatus != status || !bytes.Equal(body, replayBody) {
		t.Fatal("valid equivalent Unicode did not replay")
	}
	pairStatus, pairBody := send(`\ud83d\ude00`)
	if pairStatus != 201 {
		t.Fatalf("valid pair rejected: %d %s", pairStatus, pairBody)
	}
	pairReplayStatus, pairReplayBody := send("😀")
	if pairReplayStatus != pairStatus || !bytes.Equal(pairBody, pairReplayBody) {
		t.Fatal("valid surrogate pair did not replay")
	}
	if count(t, pool, "SELECT count(*) FROM idempotency_records") != 2 {
		t.Fatal("unexpected key reservations")
	}
	invariants(t, pool)
}

func TestFinancialTablesRejectOwnerTruncate(t *testing.T) {
	s, pool := setup(t)
	create(t, s, request("truncate"))
	for _, target := range []string{"wallets CASCADE", "transfers CASCADE", "ledger_entries", "idempotency_records", "wallets,transfers,ledger_entries,idempotency_records"} {
		t.Run(target, func(t *testing.T) {
			tx, err := pool.Begin(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback(context.Background()) }()
			_, err = tx.Exec(context.Background(), "TRUNCATE "+target)
			requireSQLState(t, err, "23514")
		})
	}
	if count(t, pool, "SELECT count(*) FROM ledger_entries") != 2 || count(t, pool, "SELECT count(*) FROM idempotency_records") != 1 {
		t.Fatal("truncate damaged history")
	}
	invariants(t, pool)
}

func TestRuntimeRoleCanTransferButCannotDestroyHistory(t *testing.T) {
	_, pool := setup(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	role := fmt.Sprintf("wallet_runtime_test_%d", time.Now().UnixNano())
	login := role + "_app"
	quotedRole := pgx.Identifier{role}.Sanitize()
	quotedLogin := pgx.Identifier{login}.Sanitize()
	var schema string
	if err := pool.QueryRow(ctx, "SELECT current_schema()").Scan(&schema); err != nil {
		t.Fatal(err)
	}
	roles, err := os.ReadFile("../../scripts/development_roles.sql")
	if err != nil {
		t.Fatal(err)
	}
	// Exercise the actual setup script with isolated cluster-wide role names.
	roleSQL := strings.NewReplacer("wallet_runtime", role, "wallet_app", login, "SCHEMA public", "SCHEMA "+pgx.Identifier{schema}.Sanitize()).Replace(string(roles))
	exec(t, pool, roleSQL)
	t.Cleanup(func() {
		exec(t, pool, "DROP OWNED BY "+quotedLogin)
		exec(t, pool, "DROP ROLE "+quotedLogin)
		exec(t, pool, "DROP OWNED BY "+quotedRole)
		exec(t, pool, "DROP ROLE "+quotedRole)
	})
	grants, err := os.ReadFile("../../scripts/runtime_grants.sql")
	if err != nil {
		t.Fatal(err)
	}
	sql := strings.NewReplacer(`:"schema"`, pgx.Identifier{schema}.Sanitize(), `:"runtime_role"`, quotedRole).Replace(string(grants))
	exec(t, pool, sql)
	config := pool.Config()
	config.ConnConfig.User = login
	config.ConnConfig.Password = login + "_dev_only"

	runtimePool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	defer runtimePool.Close()
	runtimeService := &transfer.Service{Store: &postgres.Store{Pool: runtimePool}}
	success := create(t, runtimeService, request("runtime"))
	if success.Status != 201 {
		t.Fatalf("runtime transfer failed: %s", success.Body)
	}
	replay := create(t, runtimeService, request("runtime"))
	if !bytes.Equal(success.Body, replay.Body) {
		t.Fatal("runtime replay failed")
	}
	failed := request("runtime-failure")
	failed.Amount = 101
	if create(t, runtimeService, failed).Status != 422 {
		t.Fatal("runtime failure could not be recorded")
	}
	for _, sql := range []string{
		"TRUNCATE ledger_entries", "TRUNCATE wallets CASCADE", "TRUNCATE transfers CASCADE", "TRUNCATE idempotency_records",
		"DELETE FROM ledger_entries", "DELETE FROM wallets", "UPDATE wallets SET opening_balance=1 WHERE id='a'",
		"UPDATE ledger_entries SET amount=1", "UPDATE transfers SET created_at=now()", "CREATE TABLE bypass(id int)",
	} {
		t.Run(sql, func(t *testing.T) { _, err := runtimePool.Exec(ctx, sql); requireSQLState(t, err, "42501") })
	}
	invariants(t, pool)
}

func TestAmbiguousJSONCannotReserveKey(t *testing.T) {
	s, pool := setup(t)
	h := httpapi.New(s, slog.New(slog.NewTextHandler(io.Discard, nil)))
	for _, suffix := range []string{`,"amount":99`, `,"AMOUNT":99`, `,"amount":null`, `,"\u0061mount":99`, `,"IDEMPOTENCYKEY":"other"`} {
		body := `{"idempotencyKey":"ambiguous","fromWalletId":"a","toWalletId":"b","amount":1` + suffix + `}`
		r := httptest.NewRequest("POST", "/transfers", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 400 {
			t.Fatalf("accepted ambiguous input: %d %s", w.Code, w.Body.String())
		}
	}
	if count(t, pool, "SELECT count(*) FROM idempotency_records") != 0 || count(t, pool, "SELECT balance FROM wallets WHERE id='a'") != 100 {
		t.Fatal("ambiguous input had side effects")
	}
	if create(t, s, request("ambiguous")).Status != 201 {
		t.Fatal("rejected input consumed its key")
	}
	invariants(t, pool)
}
