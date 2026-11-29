// Package invariants checks the ledger rules from
// docs/design/01-test-strategy.md §3 against the real database state.
//
// Every database test calls Assert at the end. Each check is a SQL query
// that returns the rows violating it, so a failure names the exact wallet
// or transfer that broke the rule.
package invariants

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

type check struct {
	name  string
	query string // returns one text column describing each violation
}

var checks = []check{
	{"ledger sums to zero per currency", `
		SELECT currency || ' net=' || sum(CASE direction WHEN 'CREDIT' THEN amount ELSE -amount END)
		  FROM ledger_entries
		 GROUP BY currency
		HAVING sum(CASE direction WHEN 'CREDIT' THEN amount ELSE -amount END) <> 0`},

	{"wallet balance equals its ledger net", `
		SELECT w.id || ' balance=' || w.balance || ' ledger=' || coalesce(l.net, 0)
		  FROM wallets w
		  LEFT JOIN (SELECT wallet_id, sum(CASE direction WHEN 'CREDIT' THEN amount ELSE -amount END) AS net
		               FROM ledger_entries GROUP BY wallet_id) l ON l.wallet_id = w.id
		 WHERE w.balance <> coalesce(l.net, 0)`},

	{"latest balance_after equals wallet balance", `
		SELECT w.id || ' balance=' || w.balance || ' last_balance_after=' || e.balance_after
		  FROM wallets w
		  JOIN LATERAL (SELECT balance_after FROM ledger_entries
		                 WHERE wallet_id = w.id ORDER BY id DESC LIMIT 1) e ON true
		 WHERE e.balance_after <> w.balance`},

	{"processed transfer has one debit on from and one credit on to", `
		SELECT t.id::text
		  FROM transfers t
		 WHERE t.status = 'PROCESSED'
		   AND (   (SELECT count(*) FROM ledger_entries e WHERE e.transfer_id = t.id) <> 2
		        OR NOT EXISTS (SELECT 1 FROM ledger_entries e
		                        WHERE e.transfer_id = t.id AND e.direction = 'DEBIT'
		                          AND e.wallet_id = t.from_wallet_id AND e.amount = t.amount)
		        OR NOT EXISTS (SELECT 1 FROM ledger_entries e
		                        WHERE e.transfer_id = t.id AND e.direction = 'CREDIT'
		                          AND e.wallet_id = t.to_wallet_id AND e.amount = t.amount))`},

	{"failed transfer has no ledger entries", `
		SELECT t.id::text FROM transfers t
		 WHERE t.status = 'FAILED' AND EXISTS (SELECT 1 FROM ledger_entries e WHERE e.transfer_id = t.id)`},

	{"no user wallet is negative", `
		SELECT id || ' balance=' || balance FROM wallets WHERE kind <> 'SYSTEM' AND balance < 0`},

	{"no transfer is left PENDING", `
		SELECT id::text FROM transfers WHERE status = 'PENDING'`},

	{"idempotency records are complete and match their transfer", `
		SELECT r.key FROM idempotency_records r
		  LEFT JOIN transfers t ON t.id = r.transfer_id
		 WHERE r.response_status IS NULL
		    OR r.response_body IS NULL
		    OR (r.transfer_id IS NOT NULL AND t.idempotency_key <> r.key)`},

	{"total money per currency is zero", `
		SELECT currency || ' total=' || sum(balance) FROM wallets GROUP BY currency HAVING sum(balance) <> 0`},
}

// Assert runs every invariant and reports each violation as a test error.
func Assert(t testing.TB, pool *pgxpool.Pool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for _, v := range Violations(ctx, pool) {
		t.Errorf("%s", v)
	}
}

// Violations runs every invariant and returns one message per broken
// rule, for callers that are not a testing.TB (such as rapid checks).
func Violations(ctx context.Context, pool *pgxpool.Pool) []string {
	var out []string
	for _, c := range checks {
		rows, err := collect(ctx, pool, c.query)
		if err != nil {
			out = append(out, fmt.Sprintf("invariant %q: query failed: %v", c.name, err))
			continue
		}
		if len(rows) > 0 {
			out = append(out, fmt.Sprintf("invariant %q violated by: %s", c.name, strings.Join(rows, "; ")))
		}
	}
	return out
}

func collect(ctx context.Context, pool *pgxpool.Pool, query string) ([]string, error) {
	rows, err := pool.Query(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, fmt.Errorf("scan: %w", err)
		}
		out = append(out, s)
	}
	return out, rows.Err()
}
