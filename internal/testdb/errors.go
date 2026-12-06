package testdb

import "errors"

// ErrNoDatabase is returned by Open when TEST_DATABASE_URL is not set.
var ErrNoDatabase = errors.New("TEST_DATABASE_URL is not set: create a database (e.g. `createdb wallet_test`) and run\n  TEST_DATABASE_URL=postgres://localhost:5432/wallet_test?sslmode=disable go test ./...")
