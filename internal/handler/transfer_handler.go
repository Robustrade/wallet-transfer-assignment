// Package handler decodes HTTP requests, calls the service and maps errors to status codes.
// It contains no business rules.
package handler

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"

	"github.com/Robustrade/wallet-transfer-assignment/internal/domain"
	"github.com/Robustrade/wallet-transfer-assignment/internal/service"
)

const maxBodyBytes = 1 << 20

// TransferCreator is the service behaviour the handler needs. The handler depends on this
// interface, not on the concrete service, so tests can use a fake.
type TransferCreator interface {
	CreateTransfer(ctx context.Context, cmd service.CreateTransferCommand) (service.Result, error)
}

// TransferHandler serves the transfer endpoints.
type TransferHandler struct {
	svc TransferCreator
}

// NewTransferHandler returns a handler that delegates to svc.
func NewTransferHandler(svc TransferCreator) *TransferHandler {
	return &TransferHandler{svc: svc}
}

// createTransferRequest is the JSON body of POST /transfers.
type createTransferRequest struct {
	IdempotencyKey string `json:"idempotencyKey"`
	FromWalletID   string `json:"fromWalletId"`
	ToWalletID     string `json:"toWalletId"`
	Amount         int64  `json:"amount"`
}

type errorBody struct {
	Error string `json:"error"`
}

// Create handles POST /transfers. It checks only the request shape. Business rules
// live in the domain and service.
func (h *TransferHandler) Create(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()

	var req createTransferRequest
	if err := dec.Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "malformed JSON body")
		return
	}
	// The body must hold exactly one JSON value. A second decode has to hit EOF;
	// anything else (another value, garbage, or data past the size limit) is rejected
	// before the service can move money.
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, "malformed JSON body")
		return
	}
	result, err := h.svc.CreateTransfer(r.Context(), service.CreateTransferCommand{
		IdempotencyKey: req.IdempotencyKey,
		FromWalletID:   req.FromWalletID,
		ToWalletID:     req.ToWalletID,
		Amount:         req.Amount,
	})
	if err != nil {
		writeServiceError(w, err)
		return
	}
	// The body is pre-encoded JSON, written as-is so a replay is byte-identical.
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(result.StatusCode)
	_, _ = w.Write(result.Body)
}

func writeServiceError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, domain.ErrInvalidInput):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, domain.ErrWalletNotFound):
		writeError(w, http.StatusNotFound, "wallet not found")
	case errors.Is(err, domain.ErrIdempotencyConflict):
		writeError(w, http.StatusUnprocessableEntity, "idempotency key reused with a different request")
	default:
		log.Printf("create transfer: %v", err)
		writeError(w, http.StatusInternalServerError, "internal error")
	}
}

func writeError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(errorBody{Error: msg})
}
