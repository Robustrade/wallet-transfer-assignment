package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/domain"
)

// ClaimIdempotencyKey inserts the key and reports whether this transaction
// now owns it. It must be the first statement of the transfer transaction.
//
// If another transaction holds an uncommitted claim on the same key, the
// INSERT waits on the primary key until that transaction ends:
//   - it committed: the insert conflicts, claimed is false, and the caller
//     loads the stored outcome (READ COMMITTED sees the committed row);
//   - it rolled back: the insert succeeds and this transaction proceeds.
//
// So concurrent duplicates are serialized by the database without an
// IN_PROGRESS state.
func (t *Tx) ClaimIdempotencyKey(ctx context.Context, key, requestHash string) (claimed bool, err error) {
	tag, err := t.tx.Exec(ctx, `
		INSERT INTO idempotency_records (key, request_hash) VALUES ($1, $2)
		ON CONFLICT (key) DO NOTHING`, key, requestHash)
	if err != nil {
		return false, fmt.Errorf("claim idempotency key: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// GetIdempotencyRecord loads the stored outcome for key.
func (t *Tx) GetIdempotencyRecord(ctx context.Context, key string) (*domain.IdempotencyRecord, error) {
	var r domain.IdempotencyRecord
	var status *int
	var transferID *string
	err := t.tx.QueryRow(ctx, `
		SELECT key, request_hash, response_status, response_body, transfer_id::text, created_at
		  FROM idempotency_records WHERE key = $1`, key,
	).Scan(&r.Key, &r.RequestHash, &status, &r.ResponseBody, &transferID, &r.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("idempotency record %q not found", key)
	}
	if err != nil {
		return nil, fmt.Errorf("get idempotency record: %w", err)
	}
	if status == nil {
		// Only visible inside the claiming transaction; a committed record
		// always has its response (the database refuses to commit one
		// without it, migration 00006).
		return nil, fmt.Errorf("idempotency record %q has no stored response", key)
	}
	r.ResponseStatus = *status
	if transferID != nil {
		r.TransferID = *transferID
	}
	return &r, nil
}

// CompleteIdempotencyRecord stores the response for a key claimed in this
// transaction. It fails if the key was not claimed or is already complete.
func (t *Tx) CompleteIdempotencyRecord(ctx context.Context, key string, status int, body []byte, transferID string) error {
	tag, err := t.tx.Exec(ctx, `
		UPDATE idempotency_records
		   SET response_status = $2, response_body = $3, transfer_id = NULLIF($4, '')::uuid
		 WHERE key = $1 AND response_status IS NULL`,
		key, status, body, transferID)
	if err != nil {
		return fmt.Errorf("complete idempotency record: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return fmt.Errorf("complete idempotency record %q: not claimed by this transaction or already complete", key)
	}
	return nil
}
