package walletpersistancedb_test

import (
	"errors"
	"fmt"
	"testing"

	walletpersistancedb "wallet-transfer-app/version1/internal/wallet-persistance-db"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestIsTimeout(t *testing.T) {
	tests := []struct {
		err  error
		want bool
	}{
		{&pgconn.PgError{Code: "55P03"}, true},                                  // lock_timeout
		{&pgconn.PgError{Code: "57014"}, true},                                  // statement_timeout
		{&pgconn.PgError{Code: "25P03"}, true},                                  // idle_in_transaction_session_timeout
		{fmt.Errorf("lock accounts: %w", &pgconn.PgError{Code: "55P03"}), true}, // wrapped
		{&pgconn.PgError{Code: "23505"}, false},                                 // unique violation
		{errors.New("connection refused"), false},
		{nil, false},
	}
	for _, tc := range tests {
		if got := walletpersistancedb.IsTimeout(tc.err); got != tc.want {
			t.Errorf("IsTimeout(%v) = %v, want %v", tc.err, got, tc.want)
		}
	}
}
