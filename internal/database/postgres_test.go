package database_test

import (
	"context"
	"testing"

	"wallet-transfer-app/version1/internal/config"
	"wallet-transfer-app/version1/internal/database"
)

// The app's pool must give every connection the Postgres timeouts from the
// settings: without them a transfer can wait for a wallet's lock for ever.
func TestNewPostgresPool_SetsSessionTimeouts(t *testing.T) {
	t.Setenv("DB_LOCK_TIMEOUT", "1500ms")
	for _, name := range []string{"DB_STATEMENT_TIMEOUT", "DB_IDLE_IN_TRANSACTION_TIMEOUT"} {
		t.Setenv(name, "") // empty counts as unset: the default applies
	}
	cfg, err := config.Load("no-such.env")
	if err != nil {
		t.Fatalf("load settings: %v", err)
	}
	cfg.DatabaseURL = cfg.TestDatabaseURL

	pool, err := database.NewPostgresPool(context.Background(), cfg)
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	defer pool.Close()

	for setting, want := range map[string]string{
		"lock_timeout":                        "1500ms", // from the environment
		"statement_timeout":                   "5s",     // defaults
		"idle_in_transaction_session_timeout": "10s",
	} {
		var got string
		if err := pool.QueryRow(context.Background(), "SHOW "+setting).Scan(&got); err != nil {
			t.Fatalf("show %s: %v", setting, err)
		}
		if got != want {
			t.Errorf("%s = %q, want %q", setting, got, want)
		}
	}
}
