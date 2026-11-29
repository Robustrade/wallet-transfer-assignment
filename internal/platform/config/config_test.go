package config

import (
	"log/slog"
	"strings"
	"testing"
	"time"
)

func env(m map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) { v, ok := m[k]; return v, ok }
}

func TestLoad_Defaults(t *testing.T) {
	c, err := Load(env(map[string]string{"DATABASE_URL": "postgres://x"}))
	if err != nil {
		t.Fatal(err)
	}
	if c.HTTPAddr != ":8080" || c.DBMaxConns != 20 || c.DBLockTimeout != 2*time.Second ||
		c.DBStatementTimeout != 3*time.Second || c.RequestTimeout != 5*time.Second ||
		!c.MigrateOnStart || c.LogLevel != slog.LevelInfo {
		t.Fatalf("unexpected defaults %+v", c)
	}
}

func TestLoad_Overrides(t *testing.T) {
	c, err := Load(env(map[string]string{
		"DATABASE_URL": "postgres://x", "HTTP_ADDR": ":9090", "DB_MAX_CONNS": "50",
		"DB_LOCK_TIMEOUT": "500ms", "REQUEST_TIMEOUT": "2s", "MIGRATE_ON_START": "false", "LOG_LEVEL": "debug",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if c.HTTPAddr != ":9090" || c.DBMaxConns != 50 || c.DBLockTimeout != 500*time.Millisecond ||
		c.RequestTimeout != 2*time.Second || c.MigrateOnStart || c.LogLevel != slog.LevelDebug {
		t.Fatalf("overrides not applied: %+v", c)
	}
}

func TestLoad_ReportsEveryProblem(t *testing.T) {
	_, err := Load(env(map[string]string{
		"DB_MAX_CONNS": "0", "DB_LOCK_TIMEOUT": "soon", "MIGRATE_ON_START": "maybe", "LOG_LEVEL": "loud",
	}))
	if err == nil {
		t.Fatal("expected errors")
	}
	for _, want := range []string{"DATABASE_URL", "DB_MAX_CONNS", "DB_LOCK_TIMEOUT", "MIGRATE_ON_START", "LOG_LEVEL"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error does not mention %s: %v", want, err)
		}
	}
}

// Postgres takes lock_timeout and statement_timeout in whole milliseconds
// and treats 0 as "no timeout", so a sub-millisecond value would silently
// turn the timeout off.
func TestLoad_DatabaseTimeoutsAreAtLeastOneMillisecond(t *testing.T) {
	for _, name := range []string{"DB_LOCK_TIMEOUT", "DB_STATEMENT_TIMEOUT"} {
		_, err := Load(env(map[string]string{"DATABASE_URL": "postgres://x", name: "500us"}))
		if err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%s=500us: error = %v, want it rejected", name, err)
		}
		c, err := Load(env(map[string]string{"DATABASE_URL": "postgres://x", name: "1ms"}))
		if err != nil {
			t.Errorf("%s=1ms: %v", name, err)
		}
		_ = c
	}
}
