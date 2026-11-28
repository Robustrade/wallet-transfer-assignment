package repository

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/shailendra3223/wallet-transfer-assignment/internal/domain"
)

type TransferTx struct {
	tx pgx.Tx
}

func (tx *TransferTx) Commit(ctx context.Context) error {
	if err := tx.tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit transaction: %w", err)
	}
	return nil
}

func (tx *TransferTx) Rollback(ctx context.Context) error {
	if err := tx.tx.Rollback(ctx); err != nil && !errors.Is(err, pgx.ErrTxClosed) {
		return fmt.Errorf("roll back transaction: %w", err)
	}
	return nil
}

func (tx *TransferTx) ReserveIdempotencyKey(ctx context.Context, key string, requestPayload []byte) (bool, error) {
	tag, err := tx.tx.Exec(ctx, `
		INSERT INTO idempotency_records (idempotency_key, request_payload)
		VALUES ($1, $2::jsonb)
		ON CONFLICT (idempotency_key) DO NOTHING
	`, key, string(requestPayload))
	if err != nil {
		return false, fmt.Errorf("reserve idempotency key: %w", err)
	}
	if tag.RowsAffected() > 1 {
		return false, fmt.Errorf("reserve idempotency key affected %d rows", tag.RowsAffected())
	}
	return tag.RowsAffected() == 1, nil
}

func (tx *TransferTx) ReadStoredResponse(ctx context.Context, key string) (StoredResponse, error) {
	var status pgtype.Int4
	var body []byte
	var completedAt pgtype.Timestamptz
	err := tx.tx.QueryRow(ctx, `
		SELECT response_status, response_body, completed_at
		FROM idempotency_records
		WHERE idempotency_key = $1
	`, key).Scan(&status, &body, &completedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return StoredResponse{}, ErrIdempotencyRecordNotFound
	}
	if err != nil {
		return StoredResponse{}, fmt.Errorf("read idempotency response: %w", err)
	}
	if !status.Valid || !completedAt.Valid || len(body) == 0 {
		return StoredResponse{}, ErrIncompleteIdempotencyRecord
	}
	return StoredResponse{
		StatusCode: int(status.Int32),
		Body:       append([]byte(nil), body...),
	}, nil
}

func (tx *TransferTx) LockWallets(ctx context.Context, sourceID, destinationID string) (*domain.Wallet, *domain.Wallet, error) {
	if sourceID == destinationID {
		return nil, nil, domain.ErrSameWallet
	}

	ids := []string{sourceID, destinationID}
	sort.Strings(ids)
	locked := make(map[string]*domain.Wallet, len(ids))
	for _, id := range ids {
		var wallet domain.Wallet
		err := tx.tx.QueryRow(ctx, `
			SELECT id, balance
			FROM wallets
			WHERE id = $1
			FOR UPDATE
		`, id).Scan(&wallet.ID, &wallet.Balance)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, nil, fmt.Errorf("lock wallet %q: %w", id, err)
		}
		locked[id] = &wallet
	}
	return locked[sourceID], locked[destinationID], nil
}

func (tx *TransferTx) CreatePendingTransfer(ctx context.Context, key, sourceID, destinationID string, amount int64) (string, error) {
	var transferID string
	err := tx.tx.QueryRow(ctx, `
		INSERT INTO transfers (
			idempotency_key, from_wallet_id, to_wallet_id, amount, status
		) VALUES ($1, $2, $3, $4, $5)
		RETURNING id::text
	`, key, sourceID, destinationID, amount, domain.TransferStatusPending).Scan(&transferID)
	if err != nil {
		return "", fmt.Errorf("create pending transfer: %w", err)
	}
	return transferID, nil
}

func (tx *TransferTx) DebitWallet(ctx context.Context, walletID string, amount int64) error {
	if amount <= 0 {
		return domain.ErrInvalidAmount
	}
	tag, err := tx.tx.Exec(ctx, `
		UPDATE wallets
		SET balance = balance - $1, updated_at = now()
		WHERE id = $2 AND balance >= $1
	`, amount, walletID)
	if err != nil {
		return fmt.Errorf("debit wallet %q: %w", walletID, err)
	}
	if tag.RowsAffected() != 1 {
		return ErrWalletBalanceConflict
	}
	return nil
}

func (tx *TransferTx) CreditWallet(ctx context.Context, walletID string, amount int64) error {
	if amount <= 0 {
		return domain.ErrInvalidAmount
	}
	maxBalance := int64(math.MaxInt64) - amount
	tag, err := tx.tx.Exec(ctx, `
		UPDATE wallets
		SET balance = balance + $1, updated_at = now()
		WHERE id = $2 AND balance <= $3
	`, amount, walletID, maxBalance)
	if err != nil {
		return fmt.Errorf("credit wallet %q: %w", walletID, err)
	}
	if tag.RowsAffected() != 1 {
		return ErrWalletBalanceConflict
	}
	return nil
}

func (tx *TransferTx) CreateLedgerEntry(ctx context.Context, entry domain.LedgerEntry) error {
	if err := entry.Validate(); err != nil {
		return err
	}
	_, err := tx.tx.Exec(ctx, `
		INSERT INTO ledger_entries (transfer_id, wallet_id, entry_type, amount)
		VALUES ($1, $2, $3, $4)
	`, entry.TransferID, entry.WalletID, entry.Type, entry.Amount)
	if err != nil {
		return fmt.Errorf("create %s ledger entry: %w", entry.Type, err)
	}
	return nil
}

func (tx *TransferTx) TransitionTransfer(ctx context.Context, transferID string, from, to domain.TransferStatus, failureReason string) error {
	if from != domain.TransferStatusPending ||
		(to != domain.TransferStatusProcessed && to != domain.TransferStatusFailed) {
		return domain.ErrInvalidStateTransition
	}
	if to == domain.TransferStatusFailed && strings.TrimSpace(failureReason) == "" {
		return domain.ErrInvalidTransfer
	}
	if to == domain.TransferStatusProcessed && failureReason != "" {
		return domain.ErrInvalidTransfer
	}

	var reason any
	if to == domain.TransferStatusFailed {
		reason = failureReason
	}
	tag, err := tx.tx.Exec(ctx, `
		UPDATE transfers
		SET status = $1, failure_reason = $2, updated_at = now()
		WHERE id = $3 AND status = $4
	`, to, reason, transferID, from)
	if err != nil {
		return fmt.Errorf("transition transfer %q: %w", transferID, err)
	}
	if tag.RowsAffected() != 1 {
		return ErrTransferStateConflict
	}
	return nil
}

func (tx *TransferTx) CompleteIdempotencyRecord(ctx context.Context, key string, statusCode int, body []byte) error {
	if statusCode < 100 || statusCode > 599 || len(body) == 0 {
		return domain.ErrInvalidIdempotencyRecord
	}
	tag, err := tx.tx.Exec(ctx, `
		UPDATE idempotency_records
		SET response_status = $1, response_body = $2, completed_at = now()
		WHERE idempotency_key = $3
		  AND response_status IS NULL
		  AND response_body IS NULL
		  AND completed_at IS NULL
	`, statusCode, body, key)
	if err != nil {
		return fmt.Errorf("complete idempotency record: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return ErrIdempotencyCompletionConflict
	}
	return nil
}
