package postgres

import (
	"context"
	"errors"
	"fmt"
	"net"
	"syscall"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestTemporaryErrors(t *testing.T) {
	for _, code := range []string{"40P01", "40001", "55P03", "57014", "53300", "57P01", "57P02", "57P03", "08006"} {
		if !Temporary(fmt.Errorf("wrapped: %w", &pgconn.PgError{Code: code})) {
			t.Errorf("%s not recognized", code)
		}
	}
	for _, err := range []error{context.Canceled, context.DeadlineExceeded, &net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}, pgconn.ErrConnClosed} {
		if !Temporary(err) {
			t.Errorf("%v not recognized", err)
		}
	}
	for _, err := range []error{nil, errors.New("unexpected"), &pgconn.PgError{Code: "23514"}} {
		if Temporary(err) {
			t.Errorf("%v incorrectly retryable", err)
		}
	}
}
