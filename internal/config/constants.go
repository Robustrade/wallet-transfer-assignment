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
)
