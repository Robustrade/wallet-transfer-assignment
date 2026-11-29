package migrations_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/testutil/invariants"
	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/testutil/testdb"
)

// SQLSTATE codes the schema is expected to raise.
const (
	integrityViolation = "23000" // our triggers
	foreignKey         = "23503"
	unique             = "23505"
	checkViolation     = "23514"
)

const (
	t1 = "11111111-1111-1111-1111-111111111111" // PROCESSED sys -> a, 1000 USD (fixture)
	t2 = "22222222-2222-2222-2222-222222222222" // used by individual cases
)

// fixture creates a funded ledger through the same shape of transaction the
// service will use, so every case starts from a valid state.
func fixture(t *testing.T) *pgxpool.Pool {
	t.Helper()
	db := testdb.New(t)
	ctx := context.Background()
	tx, err := db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	for _, s := range []string{
		`INSERT INTO wallets (id, kind, currency) VALUES
		   ('sys', 'SYSTEM', 'USD'), ('a', 'USER', 'USD'), ('b', 'USER', 'USD'), ('e', 'USER', 'EUR')`,
		`INSERT INTO transfers (id, idempotency_key, from_wallet_id, to_wallet_id, amount, currency)
		 VALUES ('` + t1 + `', 'seed', 'sys', 'a', 1000, 'USD')`,
		`UPDATE wallets SET balance = balance - 1000 WHERE id = 'sys'`,
		`UPDATE wallets SET balance = balance + 1000 WHERE id = 'a'`,
		`INSERT INTO ledger_entries (transfer_id, wallet_id, direction, amount, currency, balance_after) VALUES
		   ('` + t1 + `', 'sys', 'DEBIT', 1000, 'USD', -1000), ('` + t1 + `', 'a', 'CREDIT', 1000, 'USD', 1000)`,
		`UPDATE transfers SET status = 'PROCESSED' WHERE id = '` + t1 + `'`,
		`INSERT INTO idempotency_records (key, request_hash, response_status, response_body, transfer_id)
		 VALUES ('seed', repeat('a', 64), 201, '{}', '` + t1 + `')`,
	} {
		if _, err := tx.Exec(ctx, s); err != nil {
			t.Fatalf("fixture: %v\n%s", err, s)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("fixture commit: %v", err)
	}
	invariants.Assert(t, db)
	return db
}

// runTx executes stmts in one transaction and returns the first error,
// including errors raised by deferred triggers at COMMIT.
func runTx(ctx context.Context, db *pgxpool.Pool, stmts ...string) error {
	tx, err := db.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	for _, s := range stmts {
		if _, err := tx.Exec(ctx, s); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func pendingT2(from, to string, amount string) string {
	return `INSERT INTO transfers (id, idempotency_key, from_wallet_id, to_wallet_id, amount, currency)
	        VALUES ('` + t2 + `', 'k2', '` + from + `', '` + to + `', ` + amount + `, 'USD')`
}

// leg inserts a ledger entry with a correct running balance_after, so each
// case reaches the rule it is about instead of the running-balance check.
func leg(wallet, direction, amount string) string {
	sign := "-"
	if direction == "CREDIT" {
		sign = "+"
	}
	return `INSERT INTO ledger_entries (transfer_id, wallet_id, direction, amount, currency, balance_after)
	        VALUES ('` + t2 + `', '` + wallet + `', '` + direction + `', ` + amount + `, 'USD',
	                COALESCE((SELECT balance_after FROM ledger_entries WHERE wallet_id = '` + wallet + `'
	                           ORDER BY id DESC LIMIT 1), 0) ` + sign + ` ` + amount + `)`
}

const processT2 = `UPDATE transfers SET status = 'PROCESSED' WHERE id = '` + t2 + `'`

func TestSchema_RejectsInvalidWrites(t *testing.T) {
	tests := []struct {
		name     string
		stmts    []string
		wantCode string
		wantText string // substring of the message or constraint name
	}{
		// ledger_entries
		{"ledger entry for a missing transfer",
			[]string{`INSERT INTO ledger_entries (transfer_id, wallet_id, direction, amount, currency, balance_after)
			          VALUES ('99999999-9999-9999-9999-999999999999', 'a', 'DEBIT', 1, 'USD', 999)`},
			foreignKey, "ledger_entries_transfer_id_fkey"},
		{"ledger entry for a missing wallet",
			[]string{pendingT2("a", "b", "10"), leg("ghost", "DEBIT", "10")},
			foreignKey, "ledger_entries_wallet_fk"},
		{"updating a ledger entry", []string{`UPDATE ledger_entries SET amount = 1`}, integrityViolation, "append-only"},
		{"deleting a ledger entry", []string{`DELETE FROM ledger_entries`}, integrityViolation, "append-only"},
		{"truncating the ledger", []string{`TRUNCATE ledger_entries`}, integrityViolation, "append-only"},
		{"two debits for one transfer",
			[]string{pendingT2("a", "b", "10"), leg("a", "DEBIT", "10"), leg("b", "DEBIT", "10")},
			unique, "ledger_entries_one_leg_per_direction"},
		{"non-positive ledger amount",
			[]string{pendingT2("a", "b", "10"), leg("a", "DEBIT", "0")},
			checkViolation, "ledger_entries_amount_check"},

		// balanced-transfer rule, checked at COMMIT
		{"processed transfer with one leg",
			[]string{pendingT2("a", "b", "10"), leg("a", "DEBIT", "10"), processT2},
			integrityViolation, "unbalanced"},
		{"processed transfer with unequal legs",
			[]string{pendingT2("a", "b", "10"), leg("a", "DEBIT", "10"), leg("b", "CREDIT", "9"), processT2},
			integrityViolation, "unbalanced"},
		{"processed transfer posted to the wrong wallet",
			[]string{pendingT2("a", "b", "10"), leg("a", "DEBIT", "10"), leg("sys", "CREDIT", "10"), processT2},
			integrityViolation, "unbalanced"},
		{"transfer committed while PENDING",
			[]string{pendingT2("a", "b", "10")},
			integrityViolation, "committed while PENDING"},
		{"failed transfer with ledger entries",
			[]string{pendingT2("a", "b", "10"), leg("a", "DEBIT", "10"), leg("b", "CREDIT", "10"),
				`UPDATE transfers SET status = 'FAILED', failure_reason = 'insufficient_funds' WHERE id = '` + t2 + `'`},
			integrityViolation, "FAILED transfer"},
		{"ledger legs added to an already processed transfer",
			[]string{`INSERT INTO ledger_entries (transfer_id, wallet_id, direction, amount, currency, balance_after)
			          VALUES ('` + t1 + `', 'b', 'DEBIT', 5, 'USD', -5)`},
			unique, "ledger_entries_one_leg_per_direction"},

		// wallet balance must equal the ledger (00004)
		{"balance changed without a ledger entry",
			[]string{`UPDATE wallets SET balance = balance + 5 WHERE id = 'b'`},
			integrityViolation, "does not match its ledger"},
		{"wallet created with a balance",
			[]string{`INSERT INTO wallets (id, currency, balance) VALUES ('c', 'USD', 100)`},
			integrityViolation, "does not match its ledger"},
		{"ledger entry with a wrong running balance",
			[]string{pendingT2("a", "b", "10"),
				`INSERT INTO ledger_entries (transfer_id, wallet_id, direction, amount, currency, balance_after)
				 VALUES ('` + t2 + `', 'a', 'DEBIT', 10, 'USD', 1000)`},
			integrityViolation, "expected 990"},
		{"balanced legs without the wallet balance changes",
			[]string{pendingT2("a", "b", "10"), leg("a", "DEBIT", "10"), leg("b", "CREDIT", "10"), processT2},
			integrityViolation, "does not match its ledger"},
		// The guards read "latest entry" as the highest id. An entry slipped in
		// with a lower id (OVERRIDING SYSTEM VALUE, or an id allocated before
		// the wallet lock) would debit a without changing its balance: the
		// deferred check would still see the older, higher-id entry.
		{"ledger entry with an id below the wallet's latest",
			[]string{pendingT2("a", "b", "10"),
				`INSERT INTO ledger_entries (id, transfer_id, wallet_id, direction, amount, currency, balance_after)
				 OVERRIDING SYSTEM VALUE VALUES (0, '` + t2 + `', 'a', 'DEBIT', 10, 'USD', 990)`,
				`UPDATE wallets SET balance = balance + 10 WHERE id = 'b'`,
				leg("b", "CREDIT", "10"), processT2},
			integrityViolation, "out of order"},
		{"lost update: balance written from a stale read",
			[]string{pendingT2("a", "b", "10"),
				`UPDATE wallets SET balance = 995 WHERE id = 'a'`, // should be 990
				`UPDATE wallets SET balance = balance + 10 WHERE id = 'b'`,
				leg("a", "DEBIT", "10"), leg("b", "CREDIT", "10"), processT2},
			integrityViolation, "does not match its ledger"},

		// transfers
		{"processed transfer moved to FAILED",
			[]string{`UPDATE transfers SET status = 'FAILED', failure_reason = 'x' WHERE id = '` + t1 + `'`},
			integrityViolation, "can no longer change"},
		{"processed transfer amount changed",
			[]string{`UPDATE transfers SET amount = 1 WHERE id = '` + t1 + `'`},
			integrityViolation, "immutable"},
		{"transfer deleted", []string{`DELETE FROM transfers WHERE id = '` + t1 + `'`}, integrityViolation, "cannot be deleted"},
		{"zero amount", []string{pendingT2("a", "b", "0")}, checkViolation, "transfers_amount_check"},
		{"negative amount", []string{pendingT2("a", "b", "-5")}, checkViolation, "transfers_amount_check"},
		{"same wallet on both sides", []string{pendingT2("a", "a", "10")}, checkViolation, "transfers_distinct_wallets"},
		{"duplicate idempotency key on transfers",
			[]string{`INSERT INTO transfers (idempotency_key, from_wallet_id, to_wallet_id, amount, currency)
			          VALUES ('seed', 'a', 'b', 1, 'USD')`},
			unique, "transfers_idempotency_key_key"},
		{"cross-currency transfer",
			[]string{`INSERT INTO transfers (idempotency_key, from_wallet_id, to_wallet_id, amount, currency)
			          VALUES ('k3', 'a', 'e', 1, 'USD')`},
			foreignKey, "transfers_to_fk"},
		{"unknown status on a pending transfer",
			[]string{pendingT2("a", "b", "10"), `UPDATE transfers SET status = 'DONE' WHERE id = '` + t2 + `'`},
			checkViolation, "transfers_status_check"},
		{"failure reason without FAILED status",
			[]string{`INSERT INTO transfers (idempotency_key, from_wallet_id, to_wallet_id, amount, currency, failure_reason)
			          VALUES ('k4', 'a', 'b', 1, 'USD', 'oops')`},
			checkViolation, "transfers_failure_reason_iff_failed"},
		{"metadata that is not an object",
			[]string{`INSERT INTO transfers (idempotency_key, from_wallet_id, to_wallet_id, amount, currency, metadata)
			          VALUES ('k5', 'a', 'b', 1, 'USD', '[1,2]')`},
			checkViolation, "transfers_metadata_is_object"},
		{"metadata over 4096 bytes",
			[]string{`INSERT INTO transfers (idempotency_key, from_wallet_id, to_wallet_id, amount, currency, metadata)
			          VALUES ('k6', 'a', 'b', 1, 'USD', jsonb_build_object('note', repeat('x', 5000)))`},
			checkViolation, "transfers_metadata_size"},

		// wallets
		{"user wallet below zero", []string{`UPDATE wallets SET balance = -1 WHERE id = 'b'`}, checkViolation, "wallets_balance_non_negative"},
		{"wallet currency changed", []string{`UPDATE wallets SET currency = 'EUR' WHERE id = 'b'`}, integrityViolation, "immutable"},
		{"wallet kind changed", []string{`UPDATE wallets SET kind = 'SYSTEM' WHERE id = 'b'`}, integrityViolation, "immutable"},
		{"wallet with ledger history deleted", []string{`DELETE FROM wallets WHERE id = 'a'`}, foreignKey, ""},
		{"second SYSTEM wallet for a currency",
			[]string{`INSERT INTO wallets (id, kind, currency) VALUES ('sys2', 'SYSTEM', 'USD')`},
			unique, "wallets_one_system_per_currency"},
		{"malformed wallet id", []string{`INSERT INTO wallets (id, currency) VALUES ('bad id', 'USD')`}, checkViolation, "wallets_id_check"},
		{"lower-case currency", []string{`INSERT INTO wallets (id, currency) VALUES ('c', 'usd')`}, checkViolation, "wallets_currency_check"},

		// idempotency_records
		{"idempotency key over 255 characters",
			[]string{`INSERT INTO idempotency_records (key, request_hash) VALUES (repeat('k', 256), repeat('a', 64))`},
			checkViolation, "idempotency_records_key_check"},
		{"malformed request hash",
			[]string{`INSERT INTO idempotency_records (key, request_hash) VALUES ('k7', 'not-a-hash')`},
			checkViolation, "idempotency_records_request_hash_check"},
		// A claimed key committed without its response would strand every later
		// retry of that key behind a 500.
		{"idempotency key committed without a response",
			[]string{`INSERT INTO idempotency_records (key, request_hash) VALUES ('k8', repeat('a', 64))`},
			integrityViolation, "without a response"},
		// A record must point at the transfer created under its own key (00007).
		{"idempotency record pointing at another key's transfer",
			[]string{pendingT2("b", "a", "10"),
				`UPDATE transfers SET status = 'FAILED', failure_reason = 'insufficient_funds' WHERE id = '` + t2 + `'`,
				`INSERT INTO idempotency_records (key, request_hash, response_status, response_body, transfer_id)
				 VALUES ('k1', repeat('c', 64), 422, '{}', '` + t2 + `')`},
			foreignKey, "idempotency_records_transfer_key_fk"},
		// A completed record is frozen; a claim can be completed once (00008).
		{"completed idempotency response changed",
			[]string{`UPDATE idempotency_records SET response_body = '{"changed":true}' WHERE key = 'seed'`},
			integrityViolation, "already completed"},
		{"completed idempotency record re-pointed at no transfer",
			[]string{`UPDATE idempotency_records SET transfer_id = NULL WHERE key = 'seed'`},
			integrityViolation, "already completed"},
		{"idempotency request hash changed on a claim",
			[]string{`INSERT INTO idempotency_records (key, request_hash) VALUES ('k10', repeat('a', 64))`,
				`UPDATE idempotency_records SET request_hash = repeat('b', 64) WHERE key = 'k10'`},
			integrityViolation, "immutable"},
		{"idempotency key renamed on a claim",
			[]string{`INSERT INTO idempotency_records (key, request_hash) VALUES ('k11', repeat('a', 64))`,
				`UPDATE idempotency_records SET key = 'k12' WHERE key = 'k11'`},
			integrityViolation, "immutable"},
		{"idempotency record deleted", []string{`DELETE FROM idempotency_records WHERE key = 'seed'`}, integrityViolation, "cannot be deleted"},
		{"idempotency records truncated", []string{`TRUNCATE idempotency_records`}, integrityViolation, "cannot be deleted"},
		{"two records pointing at one transfer",
			[]string{`INSERT INTO idempotency_records (key, request_hash, response_status, response_body, transfer_id)
			          VALUES ('other', repeat('b', 64), 201, '{}', '` + t1 + `')`},
			unique, "idempotency_records_transfer_id_key"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			db := fixture(t)
			err := runTx(context.Background(), db, tt.stmts...)

			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) {
				t.Fatalf("expected Postgres error %s, got %v", tt.wantCode, err)
			}
			if pgErr.Code != tt.wantCode {
				t.Fatalf("SQLSTATE = %s, want %s (%s)", pgErr.Code, tt.wantCode, pgErr.Message)
			}
			if tt.wantText != "" &&
				!strings.Contains(pgErr.Message, tt.wantText) && pgErr.ConstraintName != tt.wantText {
				t.Fatalf("error %q (constraint %q) does not mention %q", pgErr.Message, pgErr.ConstraintName, tt.wantText)
			}
			invariants.Assert(t, db) // the rejected write left nothing behind
		})
	}
}

func TestSchema_AllowsValidWrites(t *testing.T) {
	tests := []struct {
		name  string
		stmts []string
	}{
		{"system wallet goes negative", []string{
			`INSERT INTO transfers (id, idempotency_key, from_wallet_id, to_wallet_id, amount, currency)
			 VALUES ('` + t2 + `', 'fund-b', 'sys', 'b', 5000, 'USD')`,
			`UPDATE wallets SET balance = balance - 5000 WHERE id = 'sys'`, // -6000
			`UPDATE wallets SET balance = balance + 5000 WHERE id = 'b'`,
			leg("sys", "DEBIT", "5000"), leg("b", "CREDIT", "5000"), processT2,
		}},
		{"balanced transfer between users", []string{
			pendingT2("a", "b", "10"),
			`UPDATE wallets SET balance = balance - 10 WHERE id = 'a'`,
			`UPDATE wallets SET balance = balance + 10 WHERE id = 'b'`,
			`INSERT INTO ledger_entries (transfer_id, wallet_id, direction, amount, currency, balance_after) VALUES
			   ('` + t2 + `', 'a', 'DEBIT', 10, 'USD', 990), ('` + t2 + `', 'b', 'CREDIT', 10, 'USD', 10)`,
			processT2,
		}},
		{"idempotency key claimed and completed in one transaction", []string{
			`INSERT INTO idempotency_records (key, request_hash) VALUES ('k9', repeat('a', 64))`,
			`UPDATE idempotency_records SET response_status = 422, response_body = '{}' WHERE key = 'k9'`,
		}},
		// The service's own path: claim, create the transfer under the same
		// key, complete the claim pointing at it.
		{"idempotency key completed with its own transfer", []string{
			`INSERT INTO idempotency_records (key, request_hash) VALUES ('k2', repeat('a', 64))`,
			pendingT2("b", "a", "10"), // created under key k2
			`UPDATE transfers SET status = 'FAILED', failure_reason = 'insufficient_funds' WHERE id = '` + t2 + `'`,
			`UPDATE idempotency_records SET response_status = 422, response_body = '{}', transfer_id = '` + t2 + `' WHERE key = 'k2'`,
		}},
		{"failed transfer without entries", []string{
			pendingT2("b", "a", "10"),
			`UPDATE transfers SET status = 'FAILED', failure_reason = 'insufficient_funds' WHERE id = '` + t2 + `'`,
		}},
		{"rows written in any order before COMMIT", []string{
			pendingT2("a", "b", "10"),
			processT2, // status first, legs later: the check is deferred to COMMIT
			`INSERT INTO ledger_entries (transfer_id, wallet_id, direction, amount, currency, balance_after) VALUES
			   ('` + t2 + `', 'b', 'CREDIT', 10, 'USD', 10), ('` + t2 + `', 'a', 'DEBIT', 10, 'USD', 990)`,
			`UPDATE wallets SET balance = balance + 10 WHERE id = 'b'`, // balances after the legs
			`UPDATE wallets SET balance = balance - 10 WHERE id = 'a'`,
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			db := fixture(t)
			if err := runTx(context.Background(), db, tt.stmts...); err != nil {
				t.Fatalf("valid write rejected: %v", err)
			}
		})
	}
}
