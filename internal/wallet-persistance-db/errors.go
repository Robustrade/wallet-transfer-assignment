package walletpersistancedb

import (
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var (
	ErrNotFound                = errors.New("record not found")
	ErrDuplicateIdempotencyKey = errors.New("duplicate idempotency key")
	ErrNotPending              = errors.New("transfer is not PENDING")
)

func notFound(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == pgUniqueViolation
}

// IsTimeout reports whether err is Postgres giving up on a statement or session
// because one of the timeouts set on the connection ran out (see
// database.SetSessionTimeouts). The database transaction it was part of is rolled
// back, so nothing it wrote was saved.
func IsTimeout(err error) bool {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		return false
	}
	switch pgErr.Code {
	case pgLockNotAvailable, pgQueryCanceled, pgIdleInTransactionTimeout:
		return true
	}
	return false
}
