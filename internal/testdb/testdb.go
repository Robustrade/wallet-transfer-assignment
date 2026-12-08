// Package testdb opens a PostgreSQL database for integration tests.
package testdb

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Open connects to the database named by TEST_DATABASE_URL, creates the schema if it is
// missing, and empties the tables. The database name must end in "_test", so a
// development database is never truncated. The test is skipped when TEST_DATABASE_URL is unset.
func Open(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set; skipping PostgreSQL integration test")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("parse TEST_DATABASE_URL: %v", err)
	}
	if !strings.HasSuffix(cfg.ConnConfig.Database, "_test") {
		t.Fatalf("refusing to truncate database %q: its name must end in _test", cfg.ConnConfig.Database)
	}
	ctx := context.Background()
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("connect to test database: %v", err)
	}
	// go test runs packages in parallel, and each package's tests share these tables.
	// Hold a session-level advisory lock from here until the test ends, so no other test
	// binary can create the schema, truncate, or read/write rows at the same time.
	// Cleanups run last-in first-out: the connection is released before pool.Close,
	// which waits for acquired connections to return.
	t.Cleanup(pool.Close)
	conn, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatalf("acquire lock connection: %v", err)
	}
	t.Cleanup(func() {
		_, _ = conn.Exec(context.Background(), `SELECT pg_advisory_unlock($1)`, testDBLockKey)
		conn.Release()
	})
	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock($1)`, testDBLockKey); err != nil {
		t.Fatalf("lock test database: %v", err)
	}

	ensureSchema(t, pool)
	if _, err := pool.Exec(ctx, `TRUNCATE ledger_entries, transfers, idempotency_records, wallets RESTART IDENTITY CASCADE`); err != nil {
		t.Fatalf("truncate tables: %v", err)
	}
	return pool
}

// testDBLockKey is the advisory lock that serializes integration tests on one server.
const testDBLockKey int64 = 727274001

// ensureSchema applies migrations/001_init.sql when the wallets table does not exist.
func ensureSchema(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	ctx := context.Background()
	var exists bool
	if err := pool.QueryRow(ctx, `SELECT to_regclass('public.wallets') IS NOT NULL`).Scan(&exists); err != nil {
		t.Fatalf("check schema: %v", err)
	}
	if exists {
		return
	}
	// This file's directory is internal/testdb, so the migrations are two levels up.
	_, thisFile, _, _ := runtime.Caller(0)
	path := filepath.Join(filepath.Dir(thisFile), "..", "..", "migrations", "001_init.sql")
	sql, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read migration: %v", err)
	}
	if _, err := pool.Exec(ctx, string(sql)); err != nil {
		t.Fatalf("apply migration: %v", err)
	}
}

// SeedWallet inserts a wallet with the given balance.
func SeedWallet(t *testing.T, pool *pgxpool.Pool, id string, balance int64) {
	t.Helper()
	if _, err := pool.Exec(context.Background(),
		`INSERT INTO wallets (wallet_id, balance) VALUES ($1, $2)`, id, balance); err != nil {
		t.Fatalf("seed wallet %s: %v", id, err)
	}
}
