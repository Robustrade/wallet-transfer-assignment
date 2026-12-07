package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"wallet-transfer-service/internal/domain"
	"wallet-transfer-service/internal/repository"

	"github.com/jackc/pgx/v5"
)

type TransferStore interface {
	Begin(context.Context) (pgx.Tx, error)
	ClaimIdempotency(context.Context, pgx.Tx, string, string) (bool, error)
	GetIdempotency(context.Context, pgx.Tx, string) (repository.IdempotencyRecord, error)
	SaveIdempotency(context.Context, pgx.Tx, string, any, int) error
	LockWallets(context.Context, pgx.Tx, string, string) (map[string]int64, error)
	CreateTransfer(context.Context, pgx.Tx, string, string, int64) (int64, error)
	UpdateWalletBalance(context.Context, pgx.Tx, string, int64) error
	AddLedgerEntry(context.Context, pgx.Tx, int64, string, string, int64) error
	SetTransferStatus(context.Context, pgx.Tx, int64, string) error
}

type TransferService struct {
	store TransferStore
}

func NewTransferService(store TransferStore) *TransferService {
	return &TransferService{store: store}
}

// Create performs the complete money movement in one PostgreSQL transaction.
// A committed idempotency record stores the exact response for future retries.
func (s *TransferService) Create(ctx context.Context, req domain.CreateTransferRequest) (domain.TransferResponse, int, error) {
	if req.IdempotencyKey == "" || req.FromWalletID == "" || req.ToWalletID == "" || req.Amount <= 0 {
		return domain.TransferResponse{}, http.StatusBadRequest, errors.New("idempotencyKey, wallet IDs and a positive amount are required")
	}
	if req.FromWalletID == req.ToWalletID {
		return domain.TransferResponse{}, http.StatusBadRequest, errors.New("source and destination wallets must be different")
	}

	requestHash := hashRequest(req)
	tx, err := s.store.Begin(ctx)
	if err != nil {
		return domain.TransferResponse{}, http.StatusInternalServerError, err
	}
	defer tx.Rollback(ctx)

	claimed, err := s.store.ClaimIdempotency(ctx, tx, req.IdempotencyKey, requestHash)
	if err != nil {
		return domain.TransferResponse{}, http.StatusInternalServerError, err
	}

	if !claimed {
		record, err := s.store.GetIdempotency(ctx, tx, req.IdempotencyKey)
		if err != nil {
			return domain.TransferResponse{}, http.StatusInternalServerError, err
		}
		if record.RequestHash != requestHash {
			return domain.TransferResponse{}, http.StatusConflict, errors.New("idempotencyKey was already used with a different request")
		}
		var original domain.TransferResponse
		if err := json.Unmarshal(record.Response, &original); err != nil {
			return domain.TransferResponse{}, http.StatusInternalServerError, fmt.Errorf("decode stored idempotency response: %w", err)
		}
		return original, record.HTTPStatus, nil
	}

	balances, err := s.store.LockWallets(ctx, tx, req.FromWalletID, req.ToWalletID)
	if err != nil {
		return domain.TransferResponse{}, http.StatusInternalServerError, err
	}

	// Missing-wallet failures are also saved, so retries return the same result.
	if _, ok := balances[req.FromWalletID]; !ok {
		return s.finishWithResponse(ctx, tx, req.IdempotencyKey,
			domain.TransferResponse{Status: "FAILED", FromWalletID: req.FromWalletID, ToWalletID: req.ToWalletID, Amount: req.Amount, Message: "source wallet not found"},
			http.StatusNotFound)
	}
	if _, ok := balances[req.ToWalletID]; !ok {
		return s.finishWithResponse(ctx, tx, req.IdempotencyKey,
			domain.TransferResponse{Status: "FAILED", FromWalletID: req.FromWalletID, ToWalletID: req.ToWalletID, Amount: req.Amount, Message: "destination wallet not found"},
			http.StatusNotFound)
	}

	transferID, err := s.store.CreateTransfer(ctx, tx, req.FromWalletID, req.ToWalletID, req.Amount)
	if err != nil {
		return domain.TransferResponse{}, http.StatusInternalServerError, err
	}

	if balances[req.FromWalletID] < req.Amount {
		if err := s.store.SetTransferStatus(ctx, tx, transferID, "FAILED"); err != nil {
			return domain.TransferResponse{}, http.StatusInternalServerError, err
		}
		return s.finishWithResponse(ctx, tx, req.IdempotencyKey,
			domain.TransferResponse{TransferID: transferID, Status: "FAILED", FromWalletID: req.FromWalletID, ToWalletID: req.ToWalletID, Amount: req.Amount, Message: "insufficient funds"},
			http.StatusUnprocessableEntity)
	}

	// Both rows are locked, so no other transfer can spend these balances
	// until this transaction commits or rolls back.
	if err := s.store.UpdateWalletBalance(ctx, tx, req.FromWalletID, -req.Amount); err != nil {
		return domain.TransferResponse{}, http.StatusInternalServerError, err
	}
	if err := s.store.UpdateWalletBalance(ctx, tx, req.ToWalletID, req.Amount); err != nil {
		return domain.TransferResponse{}, http.StatusInternalServerError, err
	}
	if err := s.store.AddLedgerEntry(ctx, tx, transferID, req.FromWalletID, "DEBIT", req.Amount); err != nil {
		return domain.TransferResponse{}, http.StatusInternalServerError, err
	}
	if err := s.store.AddLedgerEntry(ctx, tx, transferID, req.ToWalletID, "CREDIT", req.Amount); err != nil {
		return domain.TransferResponse{}, http.StatusInternalServerError, err
	}
	if err := s.store.SetTransferStatus(ctx, tx, transferID, "PROCESSED"); err != nil {
		return domain.TransferResponse{}, http.StatusInternalServerError, err
	}

	response := domain.TransferResponse{
		TransferID: transferID, Status: "PROCESSED",
		FromWalletID: req.FromWalletID, ToWalletID: req.ToWalletID,
		Amount: req.Amount, Message: "transfer completed successfully",
	}
	if err := s.store.SaveIdempotency(ctx, tx, req.IdempotencyKey, response, http.StatusCreated); err != nil {
		return domain.TransferResponse{}, http.StatusInternalServerError, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.TransferResponse{}, http.StatusInternalServerError, err
	}
	return response, http.StatusCreated, nil
}

func (s *TransferService) finishWithResponse(ctx context.Context, tx pgx.Tx, key string, response domain.TransferResponse, status int) (domain.TransferResponse, int, error) {
	if err := s.store.SaveIdempotency(ctx, tx, key, response, status); err != nil {
		return domain.TransferResponse{}, http.StatusInternalServerError, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.TransferResponse{}, http.StatusInternalServerError, err
	}
	return response, status, nil
}

func hashRequest(req domain.CreateTransferRequest) string {
	// Hash only business fields, not JSON formatting or property order.
	canonical := fmt.Sprintf("%s|%s|%d", req.FromWalletID, req.ToWalletID, req.Amount)
	sum := sha256.Sum256([]byte(canonical))
	return hex.EncodeToString(sum[:])
}
