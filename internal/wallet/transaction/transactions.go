package transaction

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
	"wallet-transfer-app/version1/internal/models"
	walletpersistancedb "wallet-transfer-app/version1/internal/wallet-persistance-db"

	"github.com/jackc/pgx/v5/pgxpool"
)

type WalletTransfer struct {
	pool  *pgxpool.Pool
	store *walletpersistancedb.Store // runs on the pool: for reads outside a transaction
}

func NewWalletTransfer(pool *pgxpool.Pool) *WalletTransfer {
	return &WalletTransfer{pool: pool, store: walletpersistancedb.NewStore(pool)}
}

// InitiateTransfer moves the amount between the two accounts. A retry with an
// idempotency key that was already used gets back the original result, or the
// original error if that transfer failed.
//
// It returns ErrTransferBusy when a database timeout cut the transfer short, for
// example while it waited for a wallet another transfer had locked. Nothing was
// saved, so a retry with the same key runs it again.
func (wt *WalletTransfer) InitiateTransfer(ctx context.Context, req *models.TransferRequest) (*models.TransferResponse, error) {
	resp, err := wt.initiateTransfer(ctx, req)
	if walletpersistancedb.IsTimeout(err) {
		return nil, ErrTransferBusy
	}
	return resp, err
}

func (wt *WalletTransfer) initiateTransfer(ctx context.Context, req *models.TransferRequest) (*models.TransferResponse, error) {
	if err := validateRequest(req); err != nil {
		return nil, err
	}

	// Fast path for a retry of a transfer that already happened.
	existing, err := wt.store.Transactions.GetByIdempotencyKey(ctx, req.IdempotencyKey)
	if err == nil {
		return originalResult(existing, req)
	}
	if !errors.Is(err, walletpersistancedb.ErrNotFound) {
		return nil, err
	}

	txn, err := wt.transfer(ctx, req)
	if errors.Is(err, walletpersistancedb.ErrDuplicateIdempotencyKey) {
		// A concurrent request with the same key committed first: return its transfer.
		existing, err := wt.store.Transactions.GetByIdempotencyKey(ctx, req.IdempotencyKey)
		if err != nil {
			return nil, err
		}
		return originalResult(existing, req)
	}
	if err != nil {
		return nil, err
	}
	return toResponse(txn), nil
}

// transfer does every read and write of the transfer in one database transaction:
// either all of it is saved or none of it is.
func (wt *WalletTransfer) transfer(ctx context.Context, req *models.TransferRequest) (*walletpersistancedb.Transaction, error) {
	tx, err := wt.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx) // no-op once Commit has succeeded

	s := walletpersistancedb.NewStore(tx)

	source, destination, err := s.Accounts.LockForTransfer(ctx, req.SourceAccountID, req.DestinationAccountID)
	if errors.Is(err, walletpersistancedb.ErrNotFound) {
		return nil, ErrAccountNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("lock accounts: %w", err)
	}

	// The transfer is recorded as PENDING first: its unique idempotency key claims
	// the request, and it then moves to FAILED or PROCESSED in this same transaction.
	txn := &walletpersistancedb.Transaction{
		SourceAccountID:      source.AccountID,
		DestinationAccountID: destination.AccountID,
		Amount:               req.Amount,
		Currency:             source.Currency,
		Status:               walletpersistancedb.TransactionStatusPending,
		IdempotencyKey:       req.IdempotencyKey,
	}
	if err := s.Transactions.Create(ctx, txn); err != nil {
		return nil, err // ErrDuplicateIdempotencyKey is handled by the caller
	}

	if ruleErr := checkTransfer(source, destination, req.Amount); ruleErr != nil {
		// Nothing has moved yet: commit the FAILED record so a retry cannot execute it later.
		if err := s.Transactions.MarkFailed(ctx, txn.TransactionID, failureReasons[ruleErr]); err != nil {
			return nil, fmt.Errorf("mark transfer failed: %w", err)
		}
		if err := tx.Commit(ctx); err != nil {
			return nil, fmt.Errorf("commit: %w", err)
		}
		return nil, ruleErr
	}

	// Safe to write absolute balances: both rows are locked until Commit.
	if err := s.Accounts.UpdateBalance(ctx, source.AccountID, source.Balance-req.Amount); err != nil {
		return nil, fmt.Errorf("debit source: %w", err)
	}
	if err := s.Accounts.UpdateBalance(ctx, destination.AccountID, destination.Balance+req.Amount); err != nil {
		return nil, fmt.Errorf("credit destination: %w", err)
	}

	lt := &walletpersistancedb.LedgerTransaction{TransactionID: txn.TransactionID}
	if err := s.Ledger.CreateLedgerTransaction(ctx, lt); err != nil {
		return nil, fmt.Errorf("create ledger transaction: %w", err)
	}
	for _, e := range []walletpersistancedb.LedgerEntry{
		{AccountID: source.AccountID, EntryType: walletpersistancedb.EntryTypeDebit},
		{AccountID: destination.AccountID, EntryType: walletpersistancedb.EntryTypeCredit},
	} {
		e.LedgerTransactionID = lt.LedgerTransactionID
		e.Amount = req.Amount
		e.Currency = txn.Currency
		if err := s.Ledger.CreateEntry(ctx, &e); err != nil {
			return nil, fmt.Errorf("create %s ledger entry: %w", e.EntryType, err)
		}
	}

	if err := s.Transactions.UpdateStatus(ctx, txn.TransactionID, walletpersistancedb.TransactionStatusProcessed); err != nil {
		return nil, fmt.Errorf("mark transfer processed: %w", err)
	}
	txn.Status = walletpersistancedb.TransactionStatusProcessed

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit: %w", err)
	}
	return txn, nil
}

// validateRequest rejects a request that can never succeed, before anything is
// read or stored. Nothing is recorded, so a retry gets the same error again.
func validateRequest(req *models.TransferRequest) error {
	switch {
	case strings.TrimSpace(req.IdempotencyKey) == "":
		return ErrMissingIdempotencyKey
	case utf8.RuneCountInString(req.IdempotencyKey) > maxIdempotencyKeyLength:
		return ErrIdempotencyKeyTooLong
	case strings.ContainsFunc(req.IdempotencyKey, unicode.IsControl): // Postgres cannot store NUL in text
		return ErrInvalidIdempotencyKey
	case req.Amount == 0:
		return ErrInvalidAmount
	case req.Amount > maxAmount:
		return ErrAmountTooLarge
	case req.SourceAccountID == req.DestinationAccountID:
		return ErrSameAccount
	}
	return nil
}

// checkTransfer applies the business rules to the locked accounts.
func checkTransfer(source, destination *walletpersistancedb.Account, amount uint64) error {
	switch {
	case source.Status != walletpersistancedb.AccountStatusActive || destination.Status != walletpersistancedb.AccountStatusActive:
		return ErrAccountNotActive
	case source.Currency != destination.Currency:
		return ErrCurrencyMismatch
	case source.Balance < amount: // also keeps the uint64 subtraction from wrapping
		return ErrInsufficientFunds
	case amount > maxAmount-destination.Balance: // the new balance would not fit in bigint
		return ErrBalanceLimitExceeded
	}
	return nil
}

// originalResult is what the first request with this idempotency key got back.
// A key reused for a different transfer is rejected instead.
func originalResult(txn *walletpersistancedb.Transaction, req *models.TransferRequest) (*models.TransferResponse, error) {
	if txn.SourceAccountID != req.SourceAccountID || txn.DestinationAccountID != req.DestinationAccountID || txn.Amount != req.Amount {
		return nil, ErrIdempotencyKeyReused
	}
	if txn.Status == walletpersistancedb.TransactionStatusFailed {
		for ruleErr, reason := range failureReasons {
			if txn.FailureReason != nil && *txn.FailureReason == reason {
				return nil, ruleErr
			}
		}
		return nil, ErrTransferFailed // failed before failure reasons were stored
	}
	return toResponse(txn), nil
}

func toResponse(t *walletpersistancedb.Transaction) *models.TransferResponse {
	return &models.TransferResponse{
		SourceAccountID:      t.SourceAccountID,
		DestinationAccountID: t.DestinationAccountID,
		Amount:               t.Amount,
		IdempotencyKey:       t.IdempotencyKey,
		Status:               t.Status,
	}
}
