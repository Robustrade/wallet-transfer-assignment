package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/domain"
)

const transferColumns = `id, idempotency_key, from_wallet_id, to_wallet_id, amount, currency,
	status, coalesce(failure_reason, ''), metadata, created_at, updated_at`

func scanTransfer(row pgx.Row) (*domain.Transfer, error) {
	var t domain.Transfer
	var metadata []byte
	if err := row.Scan(&t.ID, &t.IdempotencyKey, &t.FromWalletID, &t.ToWalletID, &t.Amount, &t.Currency,
		&t.Status, &t.FailureReason, &metadata, &t.CreatedAt, &t.UpdatedAt); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(metadata, &t.Metadata); err != nil {
		return nil, fmt.Errorf("decode transfer metadata: %w", err)
	}
	return &t, nil
}

// InsertTransfer stores a new PENDING transfer and fills in its ID and
// timestamps. The wallets must already be locked (see LockWalletsForTransfer).
func (t *Tx) InsertTransfer(ctx context.Context, tr *domain.Transfer) error {
	if tr.Status != domain.StatusPending {
		return fmt.Errorf("insert transfer: status %s, want PENDING", tr.Status)
	}
	metadata, err := json.Marshal(tr.Metadata)
	if err != nil {
		return fmt.Errorf("encode transfer metadata: %w", err)
	}
	err = t.tx.QueryRow(ctx, `
		INSERT INTO transfers (idempotency_key, from_wallet_id, to_wallet_id, amount, currency, status, metadata)
		VALUES ($1, $2, $3, $4, $5, 'PENDING', $6)
		RETURNING id, created_at, updated_at`,
		tr.IdempotencyKey, tr.FromWalletID, tr.ToWalletID, tr.Amount, tr.Currency, metadata,
	).Scan(&tr.ID, &tr.CreatedAt, &tr.UpdatedAt)
	if err != nil {
		return fmt.Errorf("insert transfer: %w", err)
	}
	return nil
}

// FinishTransfer persists the PROCESSED or FAILED state already set on tr.
// The update is guarded by status = 'PENDING', so a transfer can finish
// only once even if two code paths try.
func (t *Tx) FinishTransfer(ctx context.Context, tr *domain.Transfer) error {
	if tr.Status != domain.StatusProcessed && tr.Status != domain.StatusFailed {
		return fmt.Errorf("finish transfer: status %s is not final", tr.Status)
	}
	err := t.tx.QueryRow(ctx, `
		UPDATE transfers
		   SET status = $2, failure_reason = NULLIF($3, ''), updated_at = now()
		 WHERE id = $1 AND status = 'PENDING'
		RETURNING updated_at`,
		tr.ID, tr.Status, tr.FailureReason,
	).Scan(&tr.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("%w: transfer %s is not PENDING", domain.ErrInvalidTransition, tr.ID)
	}
	if err != nil {
		return fmt.Errorf("finish transfer: %w", err)
	}
	return nil
}

// GetTransfer reads a transfer by id. A malformed id is reported as not
// found rather than as a server error.
func (s *Store) GetTransfer(ctx context.Context, id string) (*domain.Transfer, error) {
	tr, err := scanTransfer(s.pool.QueryRow(ctx, `SELECT `+transferColumns+` FROM transfers WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) || pgCode(err) == codeInvalidTextRepresentation {
		return nil, fmt.Errorf("%w: %s", domain.ErrTransferNotFound, id)
	}
	if err != nil {
		return nil, classify(fmt.Errorf("get transfer %s: %w", id, err))
	}
	return tr, nil
}

const codeInvalidTextRepresentation = "22P02" // e.g. a malformed UUID
