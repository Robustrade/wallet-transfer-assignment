package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strings"

	"github.com/vidyadharbusam/wallet-transfer-assignment/internal/domain"
	"github.com/vidyadharbusam/wallet-transfer-assignment/internal/repository"
)

var ErrInvalidRequest = errors.New("invalid transfer request")

type TransferRequest struct {
	IdempotencyKey string `json:"idempotencyKey"`
	FromWalletID   string `json:"fromWalletId"`
	ToWalletID     string `json:"toWalletId"`
	Amount         int64  `json:"amount"`
}

type TransferResponse struct {
	TransferID string                `json:"transferId"`
	Status     domain.TransferStatus `json:"status"`
	Error      *ResponseError        `json:"error,omitempty"`
}

type ResponseError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type Result struct {
	HTTPStatus int
	Body       []byte
	Replayed   bool
}

type TransferService struct {
	store *repository.Store
}

func NewTransferService(store *repository.Store) *TransferService {
	return &TransferService{store: store}
}

func (s *TransferService) CreateTransfer(
	ctx context.Context,
	request TransferRequest,
) (Result, error) {
	request.IdempotencyKey = strings.TrimSpace(request.IdempotencyKey)
	request.FromWalletID = strings.TrimSpace(request.FromWalletID)
	request.ToWalletID = strings.TrimSpace(request.ToWalletID)
	if request.IdempotencyKey == "" ||
		len(request.IdempotencyKey) > MaxIdempotencyKeyBytes ||
		!validWalletID(request.FromWalletID) ||
		!validWalletID(request.ToWalletID) ||
		request.Amount <= 0 {
		return Result{}, ErrInvalidRequest
	}

	requestHash, err := hashRequest(request)
	if err != nil {
		return Result{}, err
	}

	tx, err := s.store.Begin(ctx)
	if err != nil {
		return Result{}, err
	}
	defer tx.Rollback(context.Background())

	record, inserted, err := tx.ClaimIdempotency(ctx, request.IdempotencyKey, requestHash)
	if err != nil {
		return Result{}, err
	}
	if !inserted {
		if record.RequestHash != requestHash {
			return conflictResult(), nil
		}
		if record.ResponseStatus == nil || len(record.ResponseBody) == 0 {
			return Result{}, repository.ErrIdempotencyIncomplete
		}
		if err := tx.Commit(ctx); err != nil {
			return Result{}, err
		}
		return Result{
			HTTPStatus: *record.ResponseStatus,
			Body:       record.ResponseBody,
			Replayed:   true,
		}, nil
	}

	transferID, err := newID("tr")
	if err != nil {
		return Result{}, err
	}
	transfer := domain.Transfer{
		ID:             transferID,
		IdempotencyKey: request.IdempotencyKey,
		FromWalletID:   request.FromWalletID,
		ToWalletID:     request.ToWalletID,
		Amount:         request.Amount,
		Status:         domain.TransferPending,
	}
	if err := tx.CreateTransfer(ctx, transfer); err != nil {
		return Result{}, err
	}

	if request.FromWalletID == request.ToWalletID {
		return finishFailure(ctx, tx, transfer, "SAME_WALLET",
			"source and destination wallets must differ", http.StatusUnprocessableEntity)
	}

	wallets, err := tx.LockWallets(ctx, []string{request.FromWalletID, request.ToWalletID})
	if err != nil {
		return Result{}, err
	}
	fromWallet, fromFound := wallets[request.FromWalletID]
	toWallet, toFound := wallets[request.ToWalletID]
	if !fromFound || !toFound {
		return finishFailure(ctx, tx, transfer, "WALLET_NOT_FOUND",
			"source or destination wallet was not found", http.StatusNotFound)
	}
	if fromWallet.Balance < request.Amount {
		return finishFailure(ctx, tx, transfer, "INSUFFICIENT_FUNDS",
			"source wallet has insufficient funds", http.StatusUnprocessableEntity)
	}
	if toWallet.Balance > math.MaxInt64-request.Amount {
		return finishFailure(ctx, tx, transfer, "BALANCE_OVERFLOW",
			"destination wallet balance would overflow", http.StatusUnprocessableEntity)
	}

	if err := tx.ApplyBalances(ctx, request.FromWalletID, request.ToWalletID, request.Amount); err != nil {
		return Result{}, err
	}
	debitID, err := newID("le")
	if err != nil {
		return Result{}, err
	}
	creditID, err := newID("le")
	if err != nil {
		return Result{}, err
	}
	if err := tx.CreateLedgerEntries(ctx, debitID, creditID, transfer); err != nil {
		return Result{}, err
	}
	if err := transfer.Process(); err != nil {
		return Result{}, err
	}
	return finish(ctx, tx, transfer, http.StatusCreated, nil)
}

func finishFailure(
	ctx context.Context,
	tx *repository.Tx,
	transfer domain.Transfer,
	code string,
	message string,
	status int,
) (Result, error) {
	if err := transfer.Fail(code); err != nil {
		return Result{}, err
	}
	return finish(ctx, tx, transfer, status, &ResponseError{Code: code, Message: message})
}

func finish(
	ctx context.Context,
	tx *repository.Tx,
	transfer domain.Transfer,
	status int,
	responseError *ResponseError,
) (Result, error) {
	if err := tx.UpdateTransfer(ctx, transfer); err != nil {
		return Result{}, err
	}
	body, err := json.Marshal(TransferResponse{
		TransferID: transfer.ID,
		Status:     transfer.Status,
		Error:      responseError,
	})
	if err != nil {
		return Result{}, fmt.Errorf("encode transfer response: %w", err)
	}
	if err := tx.CompleteIdempotency(ctx, transfer.IdempotencyKey, status, body); err != nil {
		return Result{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Result{}, err
	}
	return Result{HTTPStatus: status, Body: body}, nil
}

func conflictResult() Result {
	body, _ := json.Marshal(map[string]ResponseError{
		"error": {
			Code:    "IDEMPOTENCY_CONFLICT",
			Message: "idempotency key was already used for a different request",
		},
	})
	return Result{HTTPStatus: http.StatusConflict, Body: body}
}

func hashRequest(request TransferRequest) (string, error) {
	canonical, err := json.Marshal(request)
	if err != nil {
		return "", fmt.Errorf("encode canonical request: %w", err)
	}
	hash := sha256.Sum256(canonical)
	return hex.EncodeToString(hash[:]), nil
}

func newID(prefix string) (string, error) {
	value := make([]byte, 16)
	if _, err := rand.Read(value); err != nil {
		return "", fmt.Errorf("generate id: %w", err)
	}
	return prefix + "_" + hex.EncodeToString(value), nil
}
