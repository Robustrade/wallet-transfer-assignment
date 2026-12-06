package config_test

import (
	"path/filepath"
	"testing"
	"time"

	"wallet-transfer-app/version1/internal/config"
)

// noEnvFile is a .env path that does not exist, so only the environment and the
// defaults apply.
func noEnvFile(t *testing.T) string {
	return filepath.Join(t.TempDir(), ".env")
}

func TestLoad_HTTPTimeoutsHaveDefaults(t *testing.T) {
	for _, name := range []string{"HTTP_READ_HEADER_TIMEOUT", "HTTP_READ_TIMEOUT", "HTTP_WRITE_TIMEOUT", "HTTP_IDLE_TIMEOUT"} {
		t.Setenv(name, "") // empty counts as unset
	}

	cfg, err := config.Load(noEnvFile(t))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	for name, got := range map[string]time.Duration{
		"read header": cfg.HTTPReadHeaderTimeout,
		"read":        cfg.HTTPReadTimeout,
		"write":       cfg.HTTPWriteTimeout,
		"idle":        cfg.HTTPIdleTimeout,
	} {
		if got <= 0 {
			t.Errorf("%s timeout = %v, want a positive default (0 means no timeout)", name, got)
		}
	}
}

func TestLoad_HTTPTimeoutsFromEnvironment(t *testing.T) {
	t.Setenv("HTTP_READ_HEADER_TIMEOUT", "1s")
	t.Setenv("HTTP_READ_TIMEOUT", "2s")
	t.Setenv("HTTP_WRITE_TIMEOUT", "3s")
	t.Setenv("HTTP_IDLE_TIMEOUT", "4s")

	cfg, err := config.Load(noEnvFile(t))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	want := [4]time.Duration{time.Second, 2 * time.Second, 3 * time.Second, 4 * time.Second}
	got := [4]time.Duration{cfg.HTTPReadHeaderTimeout, cfg.HTTPReadTimeout, cfg.HTTPWriteTimeout, cfg.HTTPIdleTimeout}
	if got != want {
		t.Errorf("timeouts (read header, read, write, idle) = %v, want %v", got, want)
	}
}

func TestLoad_InvalidHTTPTimeoutIsAnError(t *testing.T) {
	t.Setenv("HTTP_WRITE_TIMEOUT", "thirty seconds")

	if _, err := config.Load(noEnvFile(t)); err == nil {
		t.Error("load succeeded, want an error for HTTP_WRITE_TIMEOUT")
	}
}

func TestLoad_DBTimeoutsHaveDefaults(t *testing.T) {
	for _, name := range []string{"DB_LOCK_TIMEOUT", "DB_STATEMENT_TIMEOUT", "DB_IDLE_IN_TRANSACTION_TIMEOUT"} {
		t.Setenv(name, "")
	}

	cfg, err := config.Load(noEnvFile(t))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	want := [3]time.Duration{3 * time.Second, 5 * time.Second, 10 * time.Second}
	got := [3]time.Duration{cfg.DBLockTimeout, cfg.DBStatementTimeout, cfg.DBIdleInTransactionTimeout}
	if got != want {
		t.Errorf("timeouts (lock, statement, idle in transaction) = %v, want %v", got, want)
	}
}

func TestLoad_DBTimeoutsFromEnvironment(t *testing.T) {
	t.Setenv("DB_LOCK_TIMEOUT", "250ms")
	t.Setenv("DB_STATEMENT_TIMEOUT", "2s")
	t.Setenv("DB_IDLE_IN_TRANSACTION_TIMEOUT", "1m")

	cfg, err := config.Load(noEnvFile(t))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	want := [3]time.Duration{250 * time.Millisecond, 2 * time.Second, time.Minute}
	got := [3]time.Duration{cfg.DBLockTimeout, cfg.DBStatementTimeout, cfg.DBIdleInTransactionTimeout}
	if got != want {
		t.Errorf("timeouts (lock, statement, idle in transaction) = %v, want %v", got, want)
	}
}
