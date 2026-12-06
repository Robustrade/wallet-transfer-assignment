package config

import "time"

// Defaults for settings that neither the environment nor the .env file sets.
const (
	defaultDatabaseURL     = "postgres://msurya_mr@localhost:5432/wallet_db?sslmode=disable"
	defaultTestDatabaseURL = "postgres://localhost:5432/wallet_test?sslmode=disable"
	defaultServerAddr      = ":8080"
	defaultShutdownTimeout = 10 * time.Second // how long in-flight requests get to finish on shutdown

	// HTTP server timeouts. Without them a client that sends its request slowly, or
	// never reads the response, holds a connection open for ever.
	defaultHTTPReadHeaderTimeout = 5 * time.Second  // to send the request headers
	defaultHTTPReadTimeout       = 10 * time.Second // to send the whole request
	defaultHTTPWriteTimeout      = 30 * time.Second // from the end of the headers to the end of the response
	defaultHTTPIdleTimeout       = 60 * time.Second // a keep-alive connection waiting for its next request

	defaultDBMaxConns        = 20
	defaultDBMinConns        = 2
	defaultDBMaxConnLifetime = time.Hour

	// Postgres timeouts. A transfer holds its wallets' row locks for milliseconds, so
	// a wait of seconds means something is stuck. All three are well under
	// defaultHTTPWriteTimeout, so the database gives up first and the client gets a
	// clean 503 instead of a dropped connection.
	defaultDBLockTimeout              = 3 * time.Second  // the longest a statement waits for a lock
	defaultDBStatementTimeout         = 5 * time.Second  // the longest a statement runs, lock wait included
	defaultDBIdleInTransactionTimeout = 10 * time.Second // then Postgres ends the session, releasing its locks
)
