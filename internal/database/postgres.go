package database

import (
	"context"
	"strconv"
	"time"
	"wallet-transfer-app/version1/internal/config"

	"github.com/jackc/pgx/v5/pgxpool"
)

// NewPostgresPool creates the single connection pool for the whole app.
// Call it once at startup and close it on shutdown.
func NewPostgresPool(ctx context.Context, cfg config.Config) (*pgxpool.Pool, error) {
	poolConfig, err := pgxpool.ParseConfig(cfg.DatabaseURL)
	if err != nil {
		return nil, err
	}

	poolConfig.MaxConns = cfg.DBMaxConns
	poolConfig.MinConns = cfg.DBMinConns
	poolConfig.MaxConnLifetime = cfg.DBMaxConnLifetime
	SetSessionTimeouts(poolConfig, cfg)

	pool, err := pgxpool.NewWithConfig(ctx, poolConfig)
	if err != nil {
		return nil, err
	}

	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, err
	}

	return pool, nil
}

// SetSessionTimeouts makes every connection of the pool use the Postgres timeouts
// in cfg, so that no query waits or runs without limit:
//   - lock_timeout: how long a statement waits for a lock, such as a wallet row
//     another transfer holds;
//   - statement_timeout: how long a statement runs, its lock wait included;
//   - idle_in_transaction_session_timeout: how long a session may sit idle inside
//     an open transaction. Postgres then ends the session, which releases its locks.
//
// They are sent as connection parameters, so they apply from the first query.
func SetSessionTimeouts(c *pgxpool.Config, cfg config.Config) {
	params := c.ConnConfig.RuntimeParams
	params["lock_timeout"] = milliseconds(cfg.DBLockTimeout)
	params["statement_timeout"] = milliseconds(cfg.DBStatementTimeout)
	params["idle_in_transaction_session_timeout"] = milliseconds(cfg.DBIdleInTransactionTimeout)
}

func milliseconds(d time.Duration) string {
	return strconv.FormatInt(d.Milliseconds(), 10) + "ms"
}
