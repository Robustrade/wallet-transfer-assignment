package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/Robustrade/wallet-transfer-assignment/internal/domain"
	"github.com/Robustrade/wallet-transfer-assignment/internal/service"
)

var _ service.IdempotencyRepository = (*idempotencyRepository)(nil)

// pgUniqueViolation is the SQLSTATE for a unique_violation error.
const pgUniqueViolation = "23505"

type idempotencyRepository struct {
	db DBTX
}

// Claim inserts the key with its request hash and no response (DESIGN.md §6 step 2).
// A unique violation means a committed transaction already holds the key. It is mapped
// to domain.ErrIdempotencyKeyExists, and the surrounding transaction is then aborted.
func (r *idempotencyRepository) Claim(ctx context.Context, key, requestHash string) error {
	_, err := r.db.Exec(ctx,
		`INSERT INTO idempotency_records (idempotent_key, request_hash) VALUES ($1, $2)`,
		key, requestHash)
	if isUniqueViolation(err) {
		return domain.ErrIdempotencyKeyExists
	}
	if err != nil {
		return fmt.Errorf("claim idempotency key: %w", err)
	}
	return nil
}

// Find loads the record for key, or returns domain.ErrNotFound.
func (r *idempotencyRepository) Find(ctx context.Context, key string) (*domain.IdempotencyRecord, error) {
	rec := domain.IdempotencyRecord{Key: key}
	var (
		status *int
		body   []byte
		tid    *int64
	)
	err := r.db.QueryRow(ctx,
		`SELECT request_hash, response_status, response_body, transfer_id
		 FROM idempotency_records WHERE idempotent_key = $1`, key,
	).Scan(&rec.RequestHash, &status, &body, &tid)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find idempotency record: %w", err)
	}
	rec.ResponseStatus = status
	rec.ResponseBody = body
	rec.TransferID = tid
	return &rec, nil
}

// Complete stores the transfer link and the response to replay, in the transfer's transaction.
func (r *idempotencyRepository) Complete(ctx context.Context, key string, transferID int64, status int, body []byte) error {
	tag, err := r.db.Exec(ctx,
		`UPDATE idempotency_records
		 SET transfer_id = $2, response_status = $3, response_body = $4
		 WHERE idempotent_key = $1`,
		key, transferID, status, body)
	if err != nil {
		return fmt.Errorf("complete idempotency record: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == pgUniqueViolation
}
