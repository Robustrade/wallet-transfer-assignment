// Package postgres implements persistence for wallets, transfers, ledger
// entries and idempotency records on PostgreSQL with pgx.
//
// All writes go through Store.WithinTx, which runs a function inside one
// READ COMMITTED transaction and retries it on serialization failures and
// deadlocks. Repositories hold no business rules; they read and write rows.
package postgres

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/domain"
)

// Store is the entry point to the database.
type Store struct {
	pool            *pgxpool.Pool
	maxAttempts     int
	baseBackoff     time.Duration
	rollbackTimeout time.Duration
}

// Option configures a Store.
type Option func(*Store)

// WithRollbackTimeout bounds the rollback that runs when a unit of work fails
// or panics. Default 5s.
func WithRollbackTimeout(d time.Duration) Option {
	return func(s *Store) {
		if d > 0 {
			s.rollbackTimeout = d
		}
	}
}

// WithMaxAttempts sets how many times WithinTx runs a function that keeps
// failing with a serialization failure or deadlock. Default 3.
func WithMaxAttempts(n int) Option {
	return func(s *Store) {
		if n > 0 {
			s.maxAttempts = n
		}
	}
}

// NewStore wraps pool. Lock and statement timeouts are set on the pool's
// connection config (RuntimeParams), not per transaction, to avoid an extra
// round trip inside every transfer.
func NewStore(pool *pgxpool.Pool, opts ...Option) *Store {
	s := &Store{pool: pool, maxAttempts: 3, baseBackoff: 10 * time.Millisecond, rollbackTimeout: 5 * time.Second}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// Tx is one unit of work. Every repository method on it runs inside the
// same database transaction.
type Tx struct {
	tx pgx.Tx
}

// WithinTx runs fn in a READ COMMITTED transaction and commits if fn
// returns nil. If fn returns an error the transaction rolls back and the
// error is returned. Business outcomes that must be persisted (such as a
// FAILED transfer) are therefore returned through fn's closure, not as an
// error.
//
// On a serialization failure (40001) or deadlock (40P01), raised by fn or
// at COMMIT, the whole function runs again in a fresh transaction, up to
// the configured attempts, with jittered backoff. fn must therefore build
// all of its state inside the call.
//
// Transient errors are wrapped with domain.ErrUnavailable. They usually
// mean nothing was committed, but an error while waiting for COMMIT to be
// acknowledged leaves the outcome unknown: the commit may have succeeded.
// Callers rely on idempotency, not on this error, to make a retry safe.
func (s *Store) WithinTx(ctx context.Context, fn func(ctx context.Context, tx *Tx) error) error {
	var err error
	for attempt := 1; ; attempt++ {
		err = s.runOnce(ctx, fn)
		if err == nil || !isRetryable(err) || attempt >= s.maxAttempts {
			break
		}
		if waitErr := sleep(ctx, s.backoff(attempt)); waitErr != nil {
			err = waitErr
			break
		}
	}
	return classify(err)
}

func (s *Store) runOnce(ctx context.Context, fn func(ctx context.Context, tx *Tx) error) (err error) {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	// Always roll back on the way out: after a successful Commit it is a
	// no-op, and it is the only thing that runs if fn panics. Without it a
	// panic would leak the connection with its row locks still held.
	// The request context may already be canceled, so rollback gets its own
	// bounded context instead: if the connection stalls, rollback gives up
	// and pgx closes the connection rather than returning it to the pool.
	defer func() {
		rbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.rollbackTimeout)
		defer cancel()
		_ = tx.Rollback(rbCtx)
	}()
	if err = fn(ctx, &Tx{tx: tx}); err != nil {
		return err
	}
	if err = tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

// backoff returns a full-jitter delay: random in [0, base * 2^(attempt-1)].
func (s *Store) backoff(attempt int) time.Duration {
	ceiling := s.baseBackoff << (attempt - 1)
	return time.Duration(rand.Int64N(int64(ceiling) + 1)) //nolint:gosec // jitter, not security
}

func sleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// SQLSTATE codes the store treats specially.
const (
	codeSerializationFailure = "40001"
	codeDeadlockDetected     = "40P01"
	codeLockNotAvailable     = "55P03" // lock_timeout
	codeQueryCanceled        = "57014" // statement_timeout
	codeAdminShutdown        = "57P01" // backend terminated
	codeTooManyConnections   = "53300"
)

func pgCode(err error) string {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code
	}
	return ""
}

func isRetryable(err error) bool {
	switch pgCode(err) {
	case codeSerializationFailure, codeDeadlockDetected:
		return true
	}
	return false
}

// classify wraps transient failures with domain.ErrUnavailable and leaves
// every other error (domain errors, integrity violations, bugs) unchanged.
func classify(err error) error {
	if err == nil {
		return nil
	}
	if isTransient(err) {
		return fmt.Errorf("%w: %w", domain.ErrUnavailable, err)
	}
	return err
}

func isTransient(err error) bool {
	code := pgCode(err)
	switch {
	case code == codeSerializationFailure, code == codeDeadlockDetected,
		code == codeLockNotAvailable, code == codeQueryCanceled,
		code == codeAdminShutdown, code == codeTooManyConnections,
		len(code) == 5 && code[:2] == "08": // connection exceptions
		return true
	case code != "":
		return false // any other server error is not transient
	}
	var connectErr *pgconn.ConnectError
	var netErr net.Error
	return errors.Is(err, context.DeadlineExceeded) ||
		errors.As(err, &connectErr) ||
		errors.As(err, &netErr) ||
		errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, net.ErrClosed) ||
		pgconn.Timeout(err)
}
