package config

import "time"

// Defaults for settings that neither the environment nor the .env file sets.
const (
	defaultDatabaseURL       = "postgres://msurya_mr@localhost:5432/wallet_db?sslmode=disable"
	defaultTestDatabaseURL   = "postgres://localhost:5432/wallet_test?sslmode=disable"
	defaultServerAddr        = ":8080"
	defaultShutdownTimeout   = 10 * time.Second // how long in-flight requests get to finish on shutdown
	defaultDBMaxConns        = 20
	defaultDBMinConns        = 2
	defaultDBMaxConnLifetime = time.Hour
)
