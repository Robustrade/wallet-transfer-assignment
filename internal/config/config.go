// Package config loads the app's runtime settings.
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strconv"
	"time"

	"github.com/joho/godotenv"
)

// Config is the app's runtime settings. Each one comes from the environment if
// set there, else from the .env file, else from its default in constants.go.
type Config struct {
	DatabaseURL     string        // DATABASE_URL
	TestDatabaseURL string        // TEST_DATABASE_URL
	ServerAddr      string        // SERVER_ADDR
	ShutdownTimeout time.Duration // SHUTDOWN_TIMEOUT, e.g. 10s

	HTTPReadHeaderTimeout time.Duration // HTTP_READ_HEADER_TIMEOUT
	HTTPReadTimeout       time.Duration // HTTP_READ_TIMEOUT
	HTTPWriteTimeout      time.Duration // HTTP_WRITE_TIMEOUT
	HTTPIdleTimeout       time.Duration // HTTP_IDLE_TIMEOUT

	DBMaxConns        int32         // DB_MAX_CONNS
	DBMinConns        int32         // DB_MIN_CONNS
	DBMaxConnLifetime time.Duration // DB_MAX_CONN_LIFETIME, e.g. 1h

	// Postgres timeouts on every connection of the pool; 0 turns one off.
	DBLockTimeout              time.Duration // DB_LOCK_TIMEOUT
	DBStatementTimeout         time.Duration // DB_STATEMENT_TIMEOUT
	DBIdleInTransactionTimeout time.Duration // DB_IDLE_IN_TRANSACTION_TIMEOUT
}

// Load reads envFile into the environment, without overriding variables that are
// already set, and returns the settings. A missing envFile is not an error.
func Load(envFile string) (Config, error) {
	if err := godotenv.Load(envFile); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return Config{}, fmt.Errorf("load %s: %w", envFile, err)
	}

	var errs []error
	str := func(name, def string) string {
		if v := os.Getenv(name); v != "" {
			return v
		}
		return def
	}
	duration := func(name string, def time.Duration) time.Duration {
		v := os.Getenv(name)
		if v == "" {
			return def
		}
		d, err := time.ParseDuration(v)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", name, err))
		}
		return d
	}
	int32Of := func(name string, def int32) int32 {
		v := os.Getenv(name)
		if v == "" {
			return def
		}
		n, err := strconv.ParseInt(v, 10, 32)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", name, err))
		}
		return int32(n)
	}

	cfg := Config{
		DatabaseURL:     str("DATABASE_URL", defaultDatabaseURL),
		TestDatabaseURL: str("TEST_DATABASE_URL", defaultTestDatabaseURL),
		ServerAddr:      str("SERVER_ADDR", defaultServerAddr),
		ShutdownTimeout: duration("SHUTDOWN_TIMEOUT", defaultShutdownTimeout),

		HTTPReadHeaderTimeout: duration("HTTP_READ_HEADER_TIMEOUT", defaultHTTPReadHeaderTimeout),
		HTTPReadTimeout:       duration("HTTP_READ_TIMEOUT", defaultHTTPReadTimeout),
		HTTPWriteTimeout:      duration("HTTP_WRITE_TIMEOUT", defaultHTTPWriteTimeout),
		HTTPIdleTimeout:       duration("HTTP_IDLE_TIMEOUT", defaultHTTPIdleTimeout),

		DBMaxConns:        int32Of("DB_MAX_CONNS", defaultDBMaxConns),
		DBMinConns:        int32Of("DB_MIN_CONNS", defaultDBMinConns),
		DBMaxConnLifetime: duration("DB_MAX_CONN_LIFETIME", defaultDBMaxConnLifetime),

		DBLockTimeout:              duration("DB_LOCK_TIMEOUT", defaultDBLockTimeout),
		DBStatementTimeout:         duration("DB_STATEMENT_TIMEOUT", defaultDBStatementTimeout),
		DBIdleInTransactionTimeout: duration("DB_IDLE_IN_TRANSACTION_TIMEOUT", defaultDBIdleInTransactionTimeout),
	}
	return cfg, errors.Join(errs...)
}
