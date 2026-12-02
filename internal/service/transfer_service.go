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
// transfer can't complete (insufficient funds), any partial balance
// change is compensated before committing, so the transaction always
// ends in a consistent state - either PROCESSED with balances moved
// and ledger entries written, or FAILED with balances unchanged.
//
// Returns the transfer, whether it was newly created by this call
// (false means an existing result was returned for a repeated
// idempotencyKey), and an error.
func ExecuteTransfer(ctx context.Context, conn *sql.DB, in TransferInput) (*domain.Transfer, bool, error) {
	if err := in.validate(); err != nil {
		return nil, false, err
	}

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = tx.Rollback() }()

	// Both wallets must exist before we claim the idempotency key. A
	// transfer row can't reference a wallet that doesn't exist (the
	// schema enforces this with a foreign key), so this has to be
	// checked up front rather than treated as a FAILED transfer - a
	// bad wallet id never creates a transfer row at all, and is safe
	// to retry once the caller fixes the id.
	if _, err := repository.GetWallet(ctx, tx, in.FromWalletID); err != nil {
		return nil, false, err
	}
	if _, err := repository.GetWallet(ctx, tx, in.ToWalletID); err != nil {
		return nil, false, err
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
		_ = tx.Rollback()
		existing, err := lookupExistingTransfer(ctx, conn, in)
		return existing, false, err
	}
	if err != nil {
		return nil, false, err
	}

	// attempt the money movement
	debitErr := repository.DebitWallet(ctx, tx, in.FromWalletID, in.Amount)
	if debitErr != nil {
		if err := finalizeTransfer(ctx, tx, &transfer, domain.StatusFailed); err != nil {
			return nil, false, err
		}
		return &transfer, true, debitErr
	}

	creditErr := repository.CreditWallet(ctx, tx, in.ToWalletID, in.Amount)
	if creditErr != nil {
		// compensate the debit so the net balance change is zero
		if err := repository.CreditWallet(ctx, tx, in.FromWalletID, in.Amount); err != nil {
			return nil, false, err
		}
		if err := finalizeTransfer(ctx, tx, &transfer, domain.StatusFailed); err != nil {
			return nil, false, err
		}
		return &transfer, true, creditErr
	}

	if err := repository.InsertLedgerEntry(ctx, tx, domain.LedgerEntry{
		TransferID: transfer.ID, WalletID: in.FromWalletID, Type: domain.EntryDebit, Amount: in.Amount,
	}); err != nil {
		return nil, false, err
	}
	if err := repository.InsertLedgerEntry(ctx, tx, domain.LedgerEntry{
		TransferID: transfer.ID, WalletID: in.ToWalletID, Type: domain.EntryCredit, Amount: in.Amount,
	}); err != nil {
		return nil, false, err
	}
	if err := finalizeTransfer(ctx, tx, &transfer, domain.StatusProcessed); err != nil {
		return nil, false, err
	}

	return &transfer, true, nil
}

// finalizeTransfer sets the given status, re-reads the row so the
// caller gets the real DB-generated timestamps, and commits - so the
// returned transfer always reflects exactly what's in the database.
func finalizeTransfer(ctx context.Context, tx *sql.Tx, transfer *domain.Transfer, status domain.TransferStatus) error {
	if err := repository.UpdateTransferStatus(ctx, tx, transfer.ID, status); err != nil {
		return err
	}
	fresh, err := repository.GetTransferByID(ctx, tx, transfer.ID)
	if err != nil {
		return err
	}
	*transfer = *fresh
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
