package service

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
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

// validate checks everything except the idempotency key itself, which
// is validated separately and earlier (see ExecuteTransfer) - a reused
// key must be checked before these field-level rules run, so a retry
// with invalid parameters is reported as a 409 conflict rather than
// whatever validation error the new parameters happen to trigger.
func (in TransferInput) validate() error {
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

// hash fingerprints the request parameters so a reused idempotencyKey
// with different parameters can be detected. It is JSON-encoded rather
// than delimiter-joined: a plain "from|to|amount" string is not
// injective for unrestricted wallet ids (e.g. from="a|b", to="c" would
// collide with from="a", to="b|c"), which could let a conflicting
// retry be silently accepted as the original request.
func (in TransferInput) hash() string {
	data, _ := json.Marshal(struct {
		From   string `json:"from"`
		To     string `json:"to"`
		Amount int64  `json:"amount"`
	}{in.FromWalletID, in.ToWalletID, in.Amount})
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// ExecuteTransfer runs a wallet-to-wallet transfer. It is safe to call
// concurrently and safe to retry with the same idempotencyKey.
//
// Everything happens in one database transaction: the PENDING claim,
// the balance changes, the ledger entries, and the final status. If the
// transfer can't complete for a known business reason (insufficient
// funds, an overflowed balance), any partial balance change is
// compensated before committing, so the transaction always ends in a
// consistent state - either PROCESSED with balances moved and ledger
// entries written, or FAILED with balances unchanged. An unexpected
// (non-business) error aborts the whole transaction instead of
// committing FAILED, so the idempotency key is never permanently
// burned by a transient infrastructure problem.
//
// Returns the transfer, whether it was newly created by this call
// (false means an existing result was returned for a repeated
// idempotencyKey), and an error.
func ExecuteTransfer(ctx context.Context, conn *sql.DB, in TransferInput) (*domain.Transfer, bool, error) {
	if in.IdempotencyKey == "" {
		return nil, false, fmt.Errorf("%w: idempotencyKey is required", ErrInvalidInput)
	}

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = tx.Rollback() }()

	// Check the idempotency key before validating anything else about
	// the request. This has to come first: if a key is reused with
	// different (even invalid) parameters, the caller should see a 409
	// conflict, not whichever unrelated validation error the new
	// parameters happen to trigger (e.g. a negative amount would
	// otherwise produce a 400 instead of the correct 409).
	existing, err := repository.GetTransferByIdempotencyKey(ctx, tx, in.IdempotencyKey)
	if err == nil {
		_ = tx.Rollback()
		if existing.RequestHash != in.hash() {
			return nil, false, ErrIdempotencyConflict
		}
		return existing, false, nil
	}
	if !errors.Is(err, repository.ErrTransferNotFound) {
		return nil, false, err
	}

	// Genuinely new key: now validate the rest of the input. The id is
	// generated only here, so a retry of an existing key never depends
	// on crypto/rand.
	if err := in.validate(); err != nil {
		return nil, false, err
	}
	id, err := newID("tr")
	if err != nil {
		return nil, false, err
	}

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
		ID:             id,
		IdempotencyKey: in.IdempotencyKey,
		RequestHash:    in.hash(),
		FromWalletID:   in.FromWalletID,
		ToWalletID:     in.ToWalletID,
		Amount:         in.Amount,
		Status:         domain.StatusPending,
	}

	err = repository.CreateTransfer(ctx, tx, transfer)
	if isUniqueConstraintErr(err) {
		// Defense in depth: with a single-connection pool every
		// transaction fully commits or rolls back before the next one
		// can even begin, so the lookup above should already catch a
		// repeated key. This remains as a fallback in case that
		// serialization assumption ever changes.
		_ = tx.Rollback()
		existing, err := lookupExistingTransfer(ctx, conn, in)
		return existing, false, err
	}
	if err != nil {
		return nil, false, err
	}

	// every transfer gets exactly two balanced ledger entries. A PROCESSED
	// transfer records the real amount; a FAILED one records zero-amount
	// entries, since no money durably moved (the debit never happened, or
	// was compensated back in this same transaction). That keeps the
	// ledger balanced and reconcilable with wallet balances while still
	// leaving an audit row pair for every attempt.
	debitErr := repository.DebitWallet(ctx, tx, in.FromWalletID, in.Amount)
	if debitErr != nil {
		if !isBusinessFailure(debitErr) {
			// transient/infra error: abort entirely rather than
			// permanently burning the idempotency key on a failure
			// that a retry could plausibly succeed at.
			return nil, false, debitErr
		}
		if err := recordLedger(ctx, tx, transfer, 0); err != nil {
			return nil, false, err
		}
		if err := finalizeTransfer(ctx, tx, &transfer, domain.StatusFailed, debitErr.Error()); err != nil {
			return nil, false, err
		}
		return &transfer, true, debitErr
	}

	creditErr := repository.CreditWallet(ctx, tx, in.ToWalletID, in.Amount)
	if creditErr != nil {
		if !isBusinessFailure(creditErr) {
			return nil, false, creditErr
		}
		// compensate the debit so the net balance change is zero
		if err := repository.CreditWallet(ctx, tx, in.FromWalletID, in.Amount); err != nil {
			return nil, false, err
		}
		if err := recordLedger(ctx, tx, transfer, 0); err != nil {
			return nil, false, err
		}
		if err := finalizeTransfer(ctx, tx, &transfer, domain.StatusFailed, creditErr.Error()); err != nil {
			return nil, false, err
		}
		return &transfer, true, creditErr
	}

	if err := recordLedger(ctx, tx, transfer, in.Amount); err != nil {
		return nil, false, err
	}
	if err := finalizeTransfer(ctx, tx, &transfer, domain.StatusProcessed, ""); err != nil {
		return nil, false, err
	}

	return &transfer, true, nil
}

// recordLedger writes the transfer's DEBIT and CREDIT entry pair.
func recordLedger(ctx context.Context, tx *sql.Tx, t domain.Transfer, amount int64) error {
	if err := repository.InsertLedgerEntry(ctx, tx, domain.LedgerEntry{
		TransferID: t.ID, WalletID: t.FromWalletID, Type: domain.EntryDebit, Amount: amount,
	}); err != nil {
		return err
	}
	return repository.InsertLedgerEntry(ctx, tx, domain.LedgerEntry{
		TransferID: t.ID, WalletID: t.ToWalletID, Type: domain.EntryCredit, Amount: amount,
	})
}

// isBusinessFailure reports whether err is a known, expected business
// outcome (as opposed to an unexpected infrastructure error). Only
// these are safe to commit as a FAILED transfer - anything else means
// we don't actually know whether the operation can be retried safely,
// so the caller aborts the transaction instead.
func isBusinessFailure(err error) bool {
	return errors.Is(err, repository.ErrInsufficientFunds) ||
		errors.Is(err, repository.ErrWalletNotFound) ||
		errors.Is(err, repository.ErrBalanceOverflow)
}

// finalizeTransfer sets the given status and failure reason, re-reads
// the row so the caller gets the real DB-generated timestamps, and
// commits - so the returned transfer always reflects exactly what's in
// the database. reason should be "" for anything other than FAILED.
func finalizeTransfer(ctx context.Context, tx *sql.Tx, transfer *domain.Transfer, status domain.TransferStatus, reason string) error {
	if err := repository.UpdateTransferStatus(ctx, tx, transfer.ID, status, reason); err != nil {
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
