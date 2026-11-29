package config

import (
	"testing"
	"time"
)

func TestLoadDefaults(t *testing.T) {
	for _, name := range []string{
		"HTTP_ADDR",
		"SHUTDOWN_TIMEOUT",
		"TRANSFER_TIMEOUT",
		"DB_HOST",
		"DB_PORT",
		"DB_NAME",
		"DB_USER",
		"DB_PASSWORD",
		"DB_SSLMODE",
		"DB_CONNECT_TIMEOUT",
	} {
		t.Setenv(name, "")
	}

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	if cfg.HTTPAddr != ":8080" {
		t.Errorf("HTTPAddr = %q, want %q", cfg.HTTPAddr, ":8080")
	}
	if cfg.Database.Host != "localhost" || cfg.Database.Port != 5432 {
		t.Errorf("database address = %s:%d, want localhost:5432", cfg.Database.Host, cfg.Database.Port)
	}
	if cfg.Database.Name != "wallet_transfer" || cfg.Database.User != "wallet_app" {
		t.Errorf("database identity = %s/%s, want wallet_transfer/wallet_app", cfg.Database.Name, cfg.Database.User)
	}
	if cfg.Database.ConnectTimeout != 5*time.Second {
		t.Errorf("ConnectTimeout = %s, want 5s", cfg.Database.ConnectTimeout)
	}
	if cfg.ShutdownTimeout != 10*time.Second {
		t.Errorf("ShutdownTimeout = %s, want 10s", cfg.ShutdownTimeout)
	}
	if cfg.TransferTimeout != 10*time.Second {
		t.Errorf("TransferTimeout = %s, want 10s", cfg.TransferTimeout)
	}
}

func TestLoadRejectsInvalidDatabasePort(t *testing.T) {
	t.Setenv("DB_PORT", "not-a-port")

	if _, err := Load(); err == nil {
		t.Fatal("Load() error = nil, want invalid DB_PORT error")
	}
}

func TestLoadRejectsNonPositiveTimeout(t *testing.T) {
	t.Setenv("DB_CONNECT_TIMEOUT", "0s")

	if _, err := Load(); err == nil {
		t.Fatal("Load() error = nil, want non-positive timeout error")
	}
}

func TestLoadTransferTimeout(t *testing.T) {
	t.Setenv("TRANSFER_TIMEOUT", "250ms")
	t.Setenv("DB_PORT", "")
	t.Setenv("DB_CONNECT_TIMEOUT", "")
	t.Setenv("SHUTDOWN_TIMEOUT", "")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.TransferTimeout != 250*time.Millisecond {
		t.Errorf("TransferTimeout = %s, want 250ms", cfg.TransferTimeout)
	}
}

func TestLoadRejectsNonPositiveTransferTimeout(t *testing.T) {
	t.Setenv("TRANSFER_TIMEOUT", "0s")
	t.Setenv("DB_PORT", "")
	if _, err := Load(); err == nil {
		t.Fatal("Load() error = nil, want non-positive TRANSFER_TIMEOUT error")
	}
}
