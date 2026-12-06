// Package testdb gives integration tests a fresh copy of the schema in db/migrations.
//
// Each test package gets its own Postgres schema (dropped and recreated on Open),
// so packages that `go test ./...` runs in parallel never share tables.
package testdb

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"wallet-transfer-app/version1/internal/config"
	"wallet-transfer-app/version1/internal/database"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Open recreates the Postgres schema called name in TEST_DATABASE_URL (from the
// environment or the project's .env file), loads db/migrations/*.sql into it, and
// returns a pool whose connections use only that schema.
func Open(name string) (*pgxpool.Pool, error) {
	ctx := context.Background()
	_, thisFile, _, _ := runtime.Caller(0)
	root := filepath.Join(filepath.Dir(thisFile), "..", "..")

	settings, err := config.Load(filepath.Join(root, ".env"))
	if err != nil {
		return nil, err
	}
	cfg, err := pgxpool.ParseConfig(settings.TestDatabaseURL)
	if err != nil {
		return nil, err
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = name
	database.SetSessionTimeouts(cfg, settings) // the same timeouts as the app's pool

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}

	// Every migration, in file-name order (Glob sorts), as `make migrate` applies them.
	files, err := filepath.Glob(filepath.Join(root, "db", "migrations", "*.sql"))
	if err != nil {
		pool.Close()
		return nil, err
	}
	var ddl []byte
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			pool.Close()
			return nil, err
		}
		ddl = append(append(ddl, b...), '\n')
	}

	setup := fmt.Sprintf("DROP SCHEMA IF EXISTS %[1]s CASCADE; CREATE SCHEMA %[1]s;\n%[2]s", name, ddl)
	if _, err := pool.Exec(ctx, setup); err != nil {
		pool.Close()
		return nil, fmt.Errorf("load schema: %w", err)
	}
	return pool, nil
}

// Reset empties every table, so each test starts from a clean database.
func Reset(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	_, err := pool.Exec(context.Background(), `TRUNCATE customers, customer_bank_accounts, accounts,
		transactions, ledger_transactions, ledger_entries, idempotency_keys CASCADE`)
	if err != nil {
		t.Fatalf("reset database: %v", err)
	}
}

// NewWallet creates a wallet (and the customer that owns it) and returns its id.
func NewWallet(t *testing.T, pool *pgxpool.Pool, balance uint64, currency, status string) uuid.UUID {
	t.Helper()
	customerID, accountID := uuid.New(), uuid.New()
	_, err := pool.Exec(context.Background(), `
		WITH c AS (INSERT INTO customers (customer_id, name) VALUES ($1, 'test customer'))
		INSERT INTO accounts (account_id, customer_id, balance, currency, status) VALUES ($2, $1, $3, $4, $5)`,
		customerID, accountID, balance, currency, status)
	if err != nil {
		t.Fatalf("create wallet: %v", err)
	}
	return accountID
}

// Balance returns the wallet's stored balance.
func Balance(t *testing.T, pool *pgxpool.Pool, accountID uuid.UUID) uint64 {
	t.Helper()
	var balance uint64
	if err := pool.QueryRow(context.Background(), `SELECT balance FROM accounts WHERE account_id = $1`, accountID).Scan(&balance); err != nil {
		t.Fatalf("read balance: %v", err)
	}
	return balance
}
