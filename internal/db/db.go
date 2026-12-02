package db

import (
	"database/sql"
	_ "embed"

	_ "github.com/mattn/go-sqlite3"
)

//go:embed schema.sql
var schema string

// Open connects to the sqlite file at path and applies the schema.
// synchronous=FULL fsyncs the WAL on every commit (the driver default,
// NORMAL, can lose a committed transaction on power loss), so a transfer
// the client was told succeeded survives a crash.
// WAL mode + busy_timeout let concurrent requests queue instead of
// failing immediately with "database is locked". _txlock=immediate
// makes every transaction grab the write lock at BEGIN, not at the
// first write, so two concurrent transfers serialize cleanly instead
// of racing to write first.
func Open(path string) (*sql.DB, error) {
	conn, err := sql.Open("sqlite3", path+"?_foreign_keys=on&_journal_mode=WAL&_synchronous=FULL&_busy_timeout=5000&_txlock=immediate")
	if err != nil {
		return nil, err
	}

	// sqlite only supports one writer at a time, keep it that way at the pool level
	conn.SetMaxOpenConns(1)

	if _, err := conn.Exec(schema); err != nil {
		_ = conn.Close()
		return nil, err
	}

	return conn, nil
}
