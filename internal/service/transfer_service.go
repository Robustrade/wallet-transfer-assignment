package service

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"

	"github.com/mattn/go-sqlite3"

	"wallet-transfer-service/internal/domain"
	"wallet-transfer-service/internal/repository"
)

var (
	ErrInvalidInput        = errors.New("invalid input")
	ErrIdempotencyConflict = errors.New("idempotency key reused with different parameters")
)

type TransferInput struct {
	IdempotencyKey string
	FromWalletID   string
	ToWalletID     string
	Amount         int64
}

func (in TransferInput) validate() error {
	if in.IdempotencyKey == "" {
		return fmt.Errorf("%w: idempotencyKey is required", ErrInvalidInput)
	}
	if in.FromWalletID == "" || in.ToWalletID == "" {
		return fmt.Errorf("%w: fromWalletId and toWalletId are required", ErrInvalidInput)
	}
	if in.FromWalletID == in.ToWalletID {
		return fmt.Errorf("%w: fromWalletId and toWalletId must differ", ErrInvalidInput)
	}
	if in.Amount <= 0 {
		return fmt.Errorf("%w: amount must be positive", ErrInvalidInput)
	}
	return nil
}

func (in TransferInput) hash() string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s|%s|%d", in.FromWalletID, in.ToWalletID, in.Amount)))
	return hex.EncodeToString(sum[:])
}

// ExecuteTransfer runs a wallet-to-wallet transfer. It is safe to call
// concurrently and safe to retry with the same idempotencyKey.
//
// Everything happens in one database transaction: the PENDING claim,
// the balance changes, the ledger entries, and the final status. If the
// transfer can't complete (insufficient funds, missing wallet), any
// partial balance change is compensated before committing, so the
// transaction always ends in a consistent state - either PROCESSED
// with balances moved and ledger entries written, or FAILED with
// balances unchanged. There is no half-applied state.
func ExecuteTransfer(ctx context.Context, conn *sql.DB, in TransferInput) (*domain.Transfer, error) {
	if err := in.validate(); err != nil {
		return nil, err
	}

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	// Both wallets must exist before we claim the idempotency key. A
	// transfer row can't reference a wallet that doesn't exist (the
	// schema enforces this with a foreign key), so this has to be
	// checked up front rather than treated as a FAILED transfer - a
	// bad wallet id never creates a transfer row at all, and is safe
	// to retry once the caller fixes the id.
	if _, err := repository.GetWallet(ctx, tx, in.FromWalletID); err != nil {
		return nil, err
	}
	if _, err := repository.GetWallet(ctx, tx, in.ToWalletID); err != nil {
		return nil, err
	}

	transfer := domain.Transfer{
		ID:             newID("tr"),
		IdempotencyKey: in.IdempotencyKey,
		RequestHash:    in.hash(),
		FromWalletID:   in.FromWalletID,
		ToWalletID:     in.ToWalletID,
		Amount:         in.Amount,
		Status:         domain.StatusPending,
	}

	err = repository.CreateTransfer(ctx, tx, transfer)
	if isUniqueConstraintErr(err) {
		// idempotency key already claimed by an earlier request. Roll back
		// now (not just via the deferred call) before querying through
		// conn - the pool has a single connection, and conn's query would
		// otherwise block forever waiting for the connection this open tx
		// is still holding.
		tx.Rollback()
		return lookupExistingTransfer(ctx, conn, in)
	}
	if err != nil {
		return nil, err
	}

	// attempt the money movement
	debitErr := repository.DebitWallet(ctx, tx, in.FromWalletID, in.Amount)
	if debitErr != nil {
		if err := failTransfer(ctx, tx, transfer.ID); err != nil {
			return nil, err
		}
		transfer.Status = domain.StatusFailed
		return &transfer, debitErr
	}

	creditErr := repository.CreditWallet(ctx, tx, in.ToWalletID, in.Amount)
	if creditErr != nil {
		// compensate the debit so the net balance change is zero
		if err := repository.CreditWallet(ctx, tx, in.FromWalletID, in.Amount); err != nil {
			return nil, err
		}
		if err := failTransfer(ctx, tx, transfer.ID); err != nil {
			return nil, err
		}
		transfer.Status = domain.StatusFailed
		return &transfer, creditErr
	}

	if err := repository.InsertLedgerEntry(ctx, tx, domain.LedgerEntry{
		TransferID: transfer.ID, WalletID: in.FromWalletID, Type: domain.EntryDebit, Amount: in.Amount,
	}); err != nil {
		return nil, err
	}
	if err := repository.InsertLedgerEntry(ctx, tx, domain.LedgerEntry{
		TransferID: transfer.ID, WalletID: in.ToWalletID, Type: domain.EntryCredit, Amount: in.Amount,
	}); err != nil {
		return nil, err
	}
	if err := repository.UpdateTransferStatus(ctx, tx, transfer.ID, domain.StatusProcessed); err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}

	transfer.Status = domain.StatusProcessed
	return &transfer, nil
}

// failTransfer marks the transfer FAILED and commits, so the failure
// is recorded even though the requested movement didn't happen.
func failTransfer(ctx context.Context, tx *sql.Tx, transferID string) error {
	if err := repository.UpdateTransferStatus(ctx, tx, transferID, domain.StatusFailed); err != nil {
		return err
	}
	return tx.Commit()
}

func lookupExistingTransfer(ctx context.Context, conn *sql.DB, in TransferInput) (*domain.Transfer, error) {
	existing, err := repository.GetTransferByIdempotencyKey(ctx, conn, in.IdempotencyKey)
	if err != nil {
		return nil, err
	}
	if existing.RequestHash != in.hash() {
		return nil, ErrIdempotencyConflict
	}
	return existing, nil
}

func isUniqueConstraintErr(err error) bool {
	var sqliteErr sqlite3.Error
	if errors.As(err, &sqliteErr) {
		return sqliteErr.ExtendedCode == sqlite3.ErrConstraintUnique
	}
	return false
}
