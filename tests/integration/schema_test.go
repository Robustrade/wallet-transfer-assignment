package integration_test

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shailendra3223/wallet-transfer-assignment/migrations"
)

func TestPostgresSchemaConstraints(t *testing.T) {
	ctx, testPool := newIsolatedPostgresPool(t)

	if err := migrations.Apply(ctx, testPool); err != nil {
		t.Fatalf("apply migrations to isolated test schema: %v", err)
	}
	if err := migrations.Apply(ctx, testPool); err != nil {
		t.Fatalf("reapply migrations: %v", err)
	}

	var migrationCount int
	if err := testPool.QueryRow(ctx, `SELECT count(*) FROM schema_migrations`).Scan(&migrationCount); err != nil {
		t.Fatalf("read migration tracking table: %v", err)
	}
	if migrationCount != 10 {
		t.Fatalf("tracked migration count = %d, want 10", migrationCount)
	}

	assertSchemaConstraints(t, ctx, testPool)
	assertIdempotencyPayloadType(t, ctx, testPool)
}

func assertIdempotencyPayloadType(t *testing.T, ctx context.Context, pool *pgxpool.Pool) {
	t.Helper()
	var dataType string
	if err := pool.QueryRow(ctx, `
		SELECT data_type
		FROM information_schema.columns
		WHERE table_schema = current_schema()
		  AND table_name = 'idempotency_records'
		  AND column_name = 'request_payload'
	`).Scan(&dataType); err != nil {
		t.Fatalf("read request payload column type: %v", err)
	}
	if dataType != "bytea" {
		t.Fatalf("request_payload type = %q, want bytea", dataType)
	}
}

func assertSchemaConstraints(t *testing.T, ctx context.Context, pool *pgxpool.Pool) {
	t.Helper()

	if _, err := pool.Exec(ctx, `
		INSERT INTO wallets (id, balance) VALUES
			('source-wallet', 100),
			('destination-wallet', 0)
	`); err != nil {
		t.Fatalf("insert valid wallets: %v", err)
	}

	t.Run("wallet balance is non-negative", func(t *testing.T) {
		_, err := pool.Exec(ctx, `INSERT INTO wallets (id, balance) VALUES ('negative-wallet', -1)`)
		assertConstraintCode(t, err, "23514")
	})

	t.Run("transfer constraints", func(t *testing.T) {
		tests := []struct {
			name     string
			key      string
			from     string
			to       string
			amount   int64
			status   string
			reason   string
			wantCode string
		}{
			{name: "positive amount", key: "zero-amount", from: "source-wallet", to: "destination-wallet", amount: 0, status: "PENDING", wantCode: "23514"},
			{name: "allowed status", key: "unknown-status", from: "source-wallet", to: "destination-wallet", amount: 1, status: "UNKNOWN", wantCode: "23514"},
			{name: "different wallets", key: "same-wallet", from: "source-wallet", to: "source-wallet", amount: 1, status: "PENDING", wantCode: "23514"},
			{name: "wallet foreign key", key: "missing-wallet", from: "source-wallet", to: "missing-wallet", amount: 1, status: "PENDING", wantCode: "23503"},
			{name: "failed state has a reason", key: "failed-without-reason", from: "source-wallet", to: "destination-wallet", amount: 1, status: "FAILED", wantCode: "23514"},
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				insertCompletedIdempotencyRecord(t, ctx, pool, tt.key)
				_, err := pool.Exec(ctx, `
					INSERT INTO transfers (
						idempotency_key, from_wallet_id, to_wallet_id, amount, status, failure_reason
					) VALUES ($1, $2, $3, $4, $5, NULLIF($6, ''))
				`, tt.key, tt.from, tt.to, tt.amount, tt.status, tt.reason)
				assertConstraintCode(t, err, tt.wantCode)
			})
		}
	})

	t.Run("idempotency record is unique and complete", func(t *testing.T) {
		insertCompletedIdempotencyRecord(t, ctx, pool, "unique-key")

		var responseBody []byte
		if err := pool.QueryRow(ctx, `
			SELECT response_body FROM idempotency_records WHERE idempotency_key = 'unique-key'
		`).Scan(&responseBody); err != nil {
			t.Fatalf("read stored response body: %v", err)
		}
		if !bytes.Equal(responseBody, []byte("{}")) {
			t.Fatalf("stored response body = %q, want original bytes %q", responseBody, "{}")
		}

		_, err := pool.Exec(ctx, `
			INSERT INTO idempotency_records (idempotency_key, request_payload, response_status, response_body, completed_at)
			VALUES ('unique-key', convert_to('{}', 'UTF8'), 201, convert_to('{}', 'UTF8'), now())
		`)
		assertConstraintCode(t, err, "23505")

		tx, err := pool.Begin(ctx)
		if err != nil {
			t.Fatalf("begin reservation transaction: %v", err)
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO idempotency_records (idempotency_key, request_payload)
			VALUES ('unfinished-key', convert_to('{}', 'UTF8'))
		`); err != nil {
			_ = tx.Rollback(ctx)
			t.Fatalf("insert idempotency reservation: %v", err)
		}
		err = tx.Commit(ctx)
		assertConstraintCode(t, err, "23514")

		tx, err = pool.Begin(ctx)
		if err != nil {
			t.Fatalf("begin completed reservation transaction: %v", err)
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO idempotency_records (idempotency_key, request_payload)
			VALUES ('completed-reservation', convert_to('{}', 'UTF8'))
		`); err != nil {
			_ = tx.Rollback(ctx)
			t.Fatalf("insert reservation to complete: %v", err)
		}
		if _, err := tx.Exec(ctx, `
			UPDATE idempotency_records
			SET response_status = 422, response_body = convert_to('{"status":"FAILED"}', 'UTF8'), completed_at = now()
			WHERE idempotency_key = 'completed-reservation'
		`); err != nil {
			_ = tx.Rollback(ctx)
			t.Fatalf("complete idempotency reservation: %v", err)
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatalf("commit completed reservation: %v", err)
		}
	})

	t.Run("ledger entry constraints", func(t *testing.T) {
		transferID := insertValidProcessedTransfer(t, ctx, pool, "ledger-transfer")

		tests := []struct {
			name       string
			walletID   string
			kind       string
			amount     int64
			transferID string
			wantCode   string
		}{
			{name: "entry type", walletID: "source-wallet", kind: "REFUND", amount: 1, wantCode: "23514"},
			{name: "positive amount", walletID: "source-wallet", kind: "DEBIT", amount: 0, wantCode: "23514"},
			{name: "wallet foreign key", walletID: "missing-wallet", kind: "DEBIT", amount: 1, wantCode: "23503"},
			{name: "transfer foreign key", walletID: "source-wallet", kind: "CREDIT", amount: 1, transferID: "00000000-0000-0000-0000-000000000001", wantCode: "23503"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				entryTransferID := transferID
				if tt.transferID != "" {
					entryTransferID = tt.transferID
				}
				_, err := pool.Exec(ctx, `
					INSERT INTO ledger_entries (transfer_id, wallet_id, entry_type, amount)
					VALUES ($1, $2, $3, $4)
				`, entryTransferID, tt.walletID, tt.kind, tt.amount)
				assertConstraintCode(t, err, tt.wantCode)
			})
		}

		if _, err := pool.Exec(ctx, `
			INSERT INTO ledger_entries (transfer_id, wallet_id, entry_type, amount)
			VALUES ($1, 'source-wallet', 'DEBIT', 1)
		`, transferID); err != nil {
			t.Fatalf("insert first valid debit: %v", err)
		}
		_, err := pool.Exec(ctx, `
			INSERT INTO ledger_entries (transfer_id, wallet_id, entry_type, amount)
			VALUES ($1, 'source-wallet', 'DEBIT', 1)
		`, transferID)
		assertConstraintCode(t, err, "23505")
	})

	t.Run("one transfer per idempotency key", func(t *testing.T) {
		key := "one-transfer-per-key"
		insertValidProcessedTransfer(t, ctx, pool, key)

		_, err := pool.Exec(ctx, `
			INSERT INTO transfers (idempotency_key, from_wallet_id, to_wallet_id, amount, status)
			VALUES ($1, 'source-wallet', 'destination-wallet', 1, 'PROCESSED')
		`, key)
		assertConstraintCode(t, err, "23505")
	})
}

func insertCompletedIdempotencyRecord(t *testing.T, ctx context.Context, pool *pgxpool.Pool, key string) {
	t.Helper()
	if _, err := pool.Exec(ctx, `
		INSERT INTO idempotency_records (
			idempotency_key, request_payload, response_status, response_body, completed_at
		) VALUES ($1, convert_to('{}', 'UTF8'), 201, convert_to('{}', 'UTF8'), now())
	`, key); err != nil {
		t.Fatalf("insert idempotency record %q: %v", key, err)
	}
}

func insertValidProcessedTransfer(t *testing.T, ctx context.Context, pool *pgxpool.Pool, key string) string {
	t.Helper()
	insertCompletedIdempotencyRecord(t, ctx, pool, key)

	var transferID string
	err := pool.QueryRow(ctx, `
		INSERT INTO transfers (idempotency_key, from_wallet_id, to_wallet_id, amount, status)
		VALUES ($1, 'source-wallet', 'destination-wallet', 1, 'PROCESSED')
		RETURNING id::text
	`, key).Scan(&transferID)
	if err != nil {
		t.Fatalf("insert transfer %q: %v", key, err)
	}
	return transferID
}

func assertConstraintCode(t *testing.T, err error, wantCode string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected PostgreSQL constraint error %s, got nil", wantCode)
	}

	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		t.Fatalf("expected PostgreSQL error %s, got %T: %v", wantCode, err, err)
	}
	if pgErr.Code != wantCode {
		t.Fatalf("PostgreSQL error code = %s, want %s: %v", pgErr.Code, wantCode, err)
	}
}
