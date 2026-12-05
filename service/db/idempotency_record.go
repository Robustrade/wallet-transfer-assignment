package db

import (
	"context"
	"database/sql"
	"fmt"

	"wallet/entity"
)

type IdempotencyRepository interface {
	// TryClaim returns true if this transaction inserted the key.
	// An existing key returns false with a nil error.
	TryClaim(ctx context.Context, record entity.DBIdempotencyRecord) (bool, error)

	FindByKey(ctx context.Context, key string) (entity.DBIdempotencyRecord, error)
}

type idempotencyRepository struct {
	tx *sql.Tx
}

func NewIdempotencyRepository(tx *sql.Tx) IdempotencyRepository {
	return &idempotencyRepository{tx: tx}
}

func (r *idempotencyRepository) TryClaim(
	ctx context.Context,
	record entity.DBIdempotencyRecord,
) (bool, error) {
	const query = `
		INSERT INTO idempotency_records (key, transfer_id, request_signature)
		VALUES ($1, $2, $3)
		ON CONFLICT (key) DO NOTHING`

	result, err := r.tx.ExecContext(ctx, query,
		record.Key,
		record.TransferId,
		record.RequestSignature,
	)
	if err != nil {
		return false, fmt.Errorf("claim idempotency key: %w", err)
	}

	inserted, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("check idempotency claim: %w", err)
	}

	return inserted == 1, nil
}

func (r *idempotencyRepository) FindByKey(
	ctx context.Context,
	key string,
) (entity.DBIdempotencyRecord, error) {
	const query = `
		SELECT key, transfer_id, request_signature, created_at, updated_at
		FROM idempotency_records
		WHERE key = $1`

	var record entity.DBIdempotencyRecord
	err := r.tx.QueryRowContext(ctx, query, key).Scan(
		&record.Key,
		&record.TransferId,
		&record.RequestSignature,
		&record.CreatedAt,
		&record.UpdatedAt,
	)
	if err != nil {
		return entity.DBIdempotencyRecord{}, fmt.Errorf("find idempotency record: %w", err)
	}

	return record, nil
}
