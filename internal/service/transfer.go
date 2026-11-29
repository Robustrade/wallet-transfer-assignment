package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"time"

	"github.com/shailendra3223/wallet-transfer-assignment/internal/domain"
	"github.com/shailendra3223/wallet-transfer-assignment/internal/repository"
)

const (
	// DefaultTransferTimeout bounds the time spent processing one transfer.
	DefaultTransferTimeout       = 10 * time.Second
	failureCodeInvalidWalletID   = "INVALID_WALLET_ID"
	failureCodeSameWallet        = "SAME_WALLET"
	failureCodeInvalidAmount     = "INVALID_AMOUNT"
	failureCodeWalletNotFound    = "WALLET_NOT_FOUND"
	failureCodeInsufficientFunds = "INSUFFICIENT_FUNDS"
	failureCodeBalanceOverflow   = "DESTINATION_BALANCE_OVERFLOW"
)

type Result struct {
	StatusCode int
	Body       []byte
	Replayed   bool
}

type TransferService struct {
	repository *repository.Repository
	timeout    time.Duration
}

func New(repo *repository.Repository) *TransferService {
	return NewWithTimeout(repo, DefaultTransferTimeout)
}

func NewWithTimeout(repo *repository.Repository, timeout time.Duration) *TransferService {
	return &TransferService{repository: repo, timeout: timeout}
}

func (s *TransferService) CreateTransfer(ctx context.Context, request domain.TransferRequest) (result Result, returnErr error) {
	if err := request.ValidateIdempotencyKey(); err != nil {
		return Result{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()

	requestPayload, err := json.Marshal(request)
	if err != nil {
		return Result{}, fmt.Errorf("marshal transfer request for idempotency: %w", err)
	}

	tx, err := s.repository.Begin(ctx)
	if err != nil {
		return Result{}, err
	}
	committed := false
	defer func() {
		if committed {
			return
		}
		rollbackCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := tx.Rollback(rollbackCtx); err != nil {
			returnErr = errors.Join(returnErr, err)
		}
	}()

	reserved, err := tx.ReserveIdempotencyKey(ctx, request.IdempotencyKey, requestPayload)
	if err != nil {
		return Result{}, err
	}

	if !reserved {
		stored, err := tx.ReadStoredResponse(ctx, request.IdempotencyKey)
		if err != nil {
			return Result{}, err
		}
		result = Result{
			StatusCode: stored.StatusCode,
			Body:       stored.Body,
			Replayed:   true,
		}
	} else {
		result, err = s.createReservedTransfer(ctx, tx, request)
		if err != nil {
			return Result{}, err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return Result{}, fmt.Errorf("commit transfer; retry with the same idempotency key if the outcome is uncertain: %w", err)
	}
	committed = true
	return result, nil
}

func (s *TransferService) createReservedTransfer(ctx context.Context, tx *repository.TransferTx, request domain.TransferRequest) (Result, error) {
	if err := request.ValidateDetails(); err != nil {
		code, ok := failureCodeForValidation(err)
		if !ok {
			return Result{}, fmt.Errorf("classify transfer validation error: %w", err)
		}
		return s.completeFailure(ctx, tx, request.IdempotencyKey, nil, code, err.Error())
	}

	source, destination, err := tx.LockWallets(ctx, request.FromWalletID, request.ToWalletID)
	if err != nil {
		return Result{}, err
	}
	if source == nil || destination == nil {
		return s.completeFailure(ctx, tx, request.IdempotencyKey, nil, failureCodeWalletNotFound, "one or both wallets do not exist")
	}

	transferID, err := tx.CreatePendingTransfer(ctx, request.IdempotencyKey, request.FromWalletID, request.ToWalletID, request.Amount)
	if err != nil {
		return Result{}, err
	}
	transfer := domain.Transfer{
		ID:             transferID,
		IdempotencyKey: request.IdempotencyKey,
		FromWalletID:   request.FromWalletID,
		ToWalletID:     request.ToWalletID,
		Amount:         request.Amount,
		Status:         domain.TransferStatusPending,
	}

	if source.Balance < request.Amount {
		return s.completeFailure(ctx, tx, request.IdempotencyKey, &transfer, failureCodeInsufficientFunds, "source wallet has insufficient funds")
	}
	if request.Amount > math.MaxInt64-destination.Balance {
		return s.completeFailure(ctx, tx, request.IdempotencyKey, &transfer, failureCodeBalanceOverflow, "destination wallet balance would overflow")
	}

	if err := tx.DebitWallet(ctx, source.ID, request.Amount); err != nil {
		return Result{}, err
	}
	if err := tx.CreditWallet(ctx, destination.ID, request.Amount); err != nil {
		return Result{}, err
	}

	if err := tx.CreateLedgerEntry(ctx, domain.LedgerEntry{
		TransferID: transferID,
		WalletID:   source.ID,
		Type:       domain.LedgerEntryTypeDebit,
		Amount:     request.Amount,
	}); err != nil {
		return Result{}, err
	}
	if err := tx.CreateLedgerEntry(ctx, domain.LedgerEntry{
		TransferID: transferID,
		WalletID:   destination.ID,
		Type:       domain.LedgerEntryTypeCredit,
		Amount:     request.Amount,
	}); err != nil {
		return Result{}, err
	}

	if err := transfer.TransitionTo(domain.TransferStatusProcessed, ""); err != nil {
		return Result{}, err
	}
	if err := tx.TransitionTransfer(ctx, transferID, domain.TransferStatusPending, domain.TransferStatusProcessed, ""); err != nil {
		return Result{}, err
	}

	responseBody, err := json.Marshal(domain.TransferResult{
		TransferID:   transferID,
		Status:       domain.TransferStatusProcessed,
		FromWalletID: request.FromWalletID,
		ToWalletID:   request.ToWalletID,
		Amount:       request.Amount,
	})
	if err != nil {
		return Result{}, fmt.Errorf("marshal processed transfer response: %w", err)
	}
	if err := tx.CompleteIdempotencyRecord(ctx, request.IdempotencyKey, http.StatusCreated, responseBody); err != nil {
		return Result{}, err
	}
	return Result{StatusCode: http.StatusCreated, Body: responseBody}, nil
}

func (s *TransferService) completeFailure(
	ctx context.Context,
	tx *repository.TransferTx,
	idempotencyKey string,
	transfer *domain.Transfer,
	code, message string,
) (Result, error) {
	result := domain.TransferResult{
		Status: domain.TransferStatusFailed,
		Error:  &domain.TransferFailure{Code: code, Message: message},
	}
	if transfer != nil {
		if err := transfer.TransitionTo(domain.TransferStatusFailed, code); err != nil {
			return Result{}, err
		}
		if err := tx.TransitionTransfer(ctx, transfer.ID, domain.TransferStatusPending, domain.TransferStatusFailed, code); err != nil {
			return Result{}, err
		}
		result.TransferID = transfer.ID
		result.FromWalletID = transfer.FromWalletID
		result.ToWalletID = transfer.ToWalletID
		result.Amount = transfer.Amount
	}

	responseBody, err := json.Marshal(result)
	if err != nil {
		return Result{}, fmt.Errorf("marshal failed transfer response: %w", err)
	}
	if err := tx.CompleteIdempotencyRecord(ctx, idempotencyKey, http.StatusUnprocessableEntity, responseBody); err != nil {
		return Result{}, err
	}
	return Result{StatusCode: http.StatusUnprocessableEntity, Body: responseBody}, nil
}

func failureCodeForValidation(err error) (string, bool) {
	switch {
	case errors.Is(err, domain.ErrInvalidWalletID):
		return failureCodeInvalidWalletID, true
	case errors.Is(err, domain.ErrSameWallet):
		return failureCodeSameWallet, true
	case errors.Is(err, domain.ErrInvalidAmount):
		return failureCodeInvalidAmount, true
	default:
		return "", false
	}
}
