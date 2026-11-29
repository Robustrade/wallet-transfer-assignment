// Package config reads service settings from the environment.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config holds every runtime setting. Defaults match docs/design/02-design.md §3.4.
type Config struct {
	DatabaseURL        string        // DATABASE_URL (required)
	HTTPAddr           string        // HTTP_ADDR, default :8080
	DBMaxConns         int32         // DB_MAX_CONNS, default 20
	DBLockTimeout      time.Duration // DB_LOCK_TIMEOUT, default 2s: a hot wallet answers 503 instead of hanging
	DBStatementTimeout time.Duration // DB_STATEMENT_TIMEOUT, default 3s
	RequestTimeout     time.Duration // REQUEST_TIMEOUT, default 5s
	ShutdownTimeout    time.Duration // SHUTDOWN_TIMEOUT, default 15s
	MigrateOnStart     bool          // MIGRATE_ON_START, default true
	LogLevel           slog.Level    // LOG_LEVEL: debug, info, warn, error; default info
}

// Load reads the configuration from lookup (os.LookupEnv in production).
func Load(lookup func(string) (string, bool)) (Config, error) {
	c := Config{
		HTTPAddr:           ":8080",
		DBMaxConns:         20,
		DBLockTimeout:      2 * time.Second,
		DBStatementTimeout: 3 * time.Second,
		RequestTimeout:     5 * time.Second,
		ShutdownTimeout:    15 * time.Second,
		MigrateOnStart:     true,
		LogLevel:           slog.LevelInfo,
	}
	var errs []error
	get := func(name string) (string, bool) {
		v, ok := lookup(name)
		v = strings.TrimSpace(v)
		return v, ok && v != ""
	}
	duration := func(name string, dst *time.Duration) {
		if v, ok := get(name); ok {
			d, err := time.ParseDuration(v)
			if err != nil || d <= 0 {
				errs = append(errs, fmt.Errorf("%s: %q is not a positive duration", name, v))
				return
			}
			*dst = d
		}
	}

	if v, ok := get("DATABASE_URL"); ok {
		c.DatabaseURL = v
	} else {
		errs = append(errs, errors.New("DATABASE_URL is required"))
	}
	if v, ok := get("HTTP_ADDR"); ok {
		c.HTTPAddr = v
	}
	if v, ok := get("DB_MAX_CONNS"); ok {
		n, err := strconv.ParseInt(v, 10, 32)
		if err != nil || n < 1 {
			errs = append(errs, fmt.Errorf("DB_MAX_CONNS: %q is not a positive integer", v))
		} else {
			c.DBMaxConns = int32(n)
		}
	}
	duration("DB_LOCK_TIMEOUT", &c.DBLockTimeout)
	duration("DB_STATEMENT_TIMEOUT", &c.DBStatementTimeout)
	duration("REQUEST_TIMEOUT", &c.RequestTimeout)
	duration("SHUTDOWN_TIMEOUT", &c.ShutdownTimeout)
	if v, ok := get("MIGRATE_ON_START"); ok {
		b, err := strconv.ParseBool(v)
		if err != nil {
			errs = append(errs, fmt.Errorf("MIGRATE_ON_START: %q is not a boolean", v))
		} else {
			c.MigrateOnStart = b
		}
	}
	if v, ok := get("LOG_LEVEL"); ok {
		if err := c.LogLevel.UnmarshalText([]byte(v)); err != nil {
			errs = append(errs, fmt.Errorf("LOG_LEVEL: %q is not debug, info, warn or error", v))
		}
	}
	return c, errors.Join(errs...)
}

// FromEnv loads the configuration from the process environment.
func FromEnv() (Config, error) { return Load(os.LookupEnv) }
