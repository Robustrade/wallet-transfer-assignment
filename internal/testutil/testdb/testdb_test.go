package testdb_test

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/testutil/invariants"
	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/testutil/testdb"
)

func TestNew_HasMigratedSchema(t *testing.T) {
	db := testdb.New(t)
	var n int
	err := db.QueryRow(context.Background(), `
		SELECT count(*) FROM information_schema.tables
		 WHERE table_schema = 'public'
		   AND table_name IN ('wallets', 'transfers', 'ledger_entries', 'idempotency_records')`).Scan(&n)
	if err != nil {
		t.Fatal(err)
	}
	if n != 4 {
		t.Fatalf("found %d of 4 tables", n)
	}
	invariants.Assert(t, db) // an empty ledger satisfies every invariant
}

func TestNew_DatabasesAreIsolated(t *testing.T) {
	a, b := testdb.New(t), testdb.New(t)
	ctx := context.Background()
	if _, err := a.Exec(ctx, `INSERT INTO wallets (id, currency) VALUES ('only_in_a', 'USD')`); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := b.QueryRow(ctx, `SELECT count(*) FROM wallets`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("database b sees %d wallets from database a", n)
	}
}

func TestNew_ParallelCallersGetTheirOwnDatabase(t *testing.T) {
	// The first call runs on the test goroutine, where t.Skip (short mode,
	// no Docker) and t.Fatal (setup failure) work; Skip and Fatal from the
	// goroutines below would not stop the test.
	testdb.New(t)

	var wg sync.WaitGroup
	names := make([]string, 8)
	for i := range names {
		wg.Add(1)
		go func() {
			defer wg.Done()
			db := testdb.New(t)
			if err := db.QueryRow(context.Background(), `SELECT current_database()`).Scan(&names[i]); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	seen := map[string]bool{}
	for _, n := range names {
		if seen[n] {
			t.Fatalf("database %s handed out twice", n)
		}
		seen[n] = true
	}
}

// recorder captures Errorf calls so we can prove the checker is not blind.
type recorder struct {
	testing.TB
	errors []string
}

func (r *recorder) Errorf(format string, args ...any) {
	r.errors = append(r.errors, fmt.Sprintf(format, args...))
}
func (r *recorder) Helper() {}

func TestInvariants_DetectViolations(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name  string
		setup func(*pgxpool.Pool) error
	}{
		{"balance without ledger entries (money from nowhere)", func(db *pgxpool.Pool) error {
			_, err := db.Exec(ctx, `INSERT INTO wallets (id, currency, balance) VALUES ('rich', 'USD', 1000)`)
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := testdb.New(t)
			testdb.DisableBalanceGuards(t, db) // the database itself would refuse these states
			if err := tt.setup(db); err != nil {
				t.Fatal(err)
			}
			rec := &recorder{TB: t}
			invariants.Assert(rec, db)
			if len(rec.errors) == 0 {
				t.Fatal("invariant checker reported nothing for a broken ledger")
			}
			t.Logf("reported as expected: %v", rec.errors)
		})
	}
}

func TestInvariants_PassForSystemFundedTransfer(t *testing.T) {
	db := testdb.New(t)
	ctx := context.Background()
	tx, err := db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	stmts := []string{
		`INSERT INTO wallets (id, kind, currency) VALUES ('system_usd', 'SYSTEM', 'USD'), ('wallet_1', 'USER', 'USD')`,
		`INSERT INTO transfers (id, idempotency_key, from_wallet_id, to_wallet_id, amount, currency)
		 VALUES ('11111111-1111-1111-1111-111111111111', 'seed-1', 'system_usd', 'wallet_1', 500, 'USD')`,
		`UPDATE wallets SET balance = balance - 500 WHERE id = 'system_usd'`,
		`UPDATE wallets SET balance = balance + 500 WHERE id = 'wallet_1'`,
		`INSERT INTO ledger_entries (transfer_id, wallet_id, direction, amount, currency, balance_after) VALUES
		 ('11111111-1111-1111-1111-111111111111', 'system_usd', 'DEBIT',  500, 'USD', -500),
		 ('11111111-1111-1111-1111-111111111111', 'wallet_1',   'CREDIT', 500, 'USD',  500)`,
		`UPDATE transfers SET status = 'PROCESSED' WHERE idempotency_key = 'seed-1'`,
		`INSERT INTO idempotency_records (key, request_hash, response_status, response_body, transfer_id)
		 VALUES ('seed-1', repeat('a', 64), 201, '{}', '11111111-1111-1111-1111-111111111111')`,
	}
	for _, s := range stmts {
		if _, err := tx.Exec(ctx, s); err != nil {
			t.Fatalf("%v\n%s", err, s)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	invariants.Assert(t, db)
}

// Open's release closes the pool and drops the database at once, so a
// test that makes many databases in a loop (rapid) does not hold them all
// until the test ends.
func TestOpen_ReleaseDropsTheDatabaseImmediately(t *testing.T) {
	owner := testdb.New(t) // a separate connection to look from
	db, release := testdb.Open(t)
	var name string
	if err := db.QueryRow(context.Background(), `SELECT current_database()`).Scan(&name); err != nil {
		t.Fatal(err)
	}
	release()
	var exists bool
	if err := owner.QueryRow(context.Background(),
		`SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)`, name).Scan(&exists); err != nil {
		t.Fatal(err)
	}
	if exists {
		t.Fatalf("database %s still exists after release", name)
	}
}
