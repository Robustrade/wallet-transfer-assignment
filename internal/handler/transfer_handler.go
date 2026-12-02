package handler

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"

	"wallet-transfer-service/internal/repository"
	"wallet-transfer-service/internal/service"
)

type transferRequest struct {
	IdempotencyKey string `json:"idempotencyKey"`
	FromWalletID   string `json:"fromWalletId"`
	ToWalletID     string `json:"toWalletId"`
	Amount         int64  `json:"amount"`
}

type transferResponse struct {
	ID             string `json:"id"`
	IdempotencyKey string `json:"idempotencyKey"`
	FromWalletID   string `json:"fromWalletId"`
	ToWalletID     string `json:"toWalletId"`
	Amount         int64  `json:"amount"`
	Status         string `json:"status"`
	Reason         string `json:"reason,omitempty"`
	CreatedAt      string `json:"createdAt"`
	UpdatedAt      string `json:"updatedAt"`
}

type errorResponse struct {
	Error string `json:"error"`
}

// NewTransferHandler returns the POST /transfers handler.
func NewTransferHandler(conn *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}

		var req transferRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON body")
			return
		}

		transfer, created, err := service.ExecuteTransfer(r.Context(), conn, service.TransferInput{
			IdempotencyKey: req.IdempotencyKey,
			FromWalletID:   req.FromWalletID,
			ToWalletID:     req.ToWalletID,
			Amount:         req.Amount,
		})

		switch {
		case errors.Is(err, service.ErrInvalidInput):
			writeError(w, http.StatusBadRequest, err.Error())
			return
		case errors.Is(err, repository.ErrWalletNotFound):
			writeError(w, http.StatusNotFound, err.Error())
			return
		case errors.Is(err, service.ErrIdempotencyConflict):
			writeError(w, http.StatusConflict, err.Error())
			return
		case err != nil && transfer == nil:
			// unexpected error (db failure etc.)
			writeError(w, http.StatusInternalServerError, "internal error")
			return
		}

		// At this point transfer is never nil: either it processed, or it
		// failed for a business reason (e.g. insufficient funds) and was
		// still recorded - that's a successful API call returning a
		// FAILED transfer resource, not an HTTP error. The reason comes
		// from the persisted record, not the transient err, so a replay
		// of the same idempotencyKey reports the same reason as the
		// original response rather than an empty one.
		resp := transferResponse{
			ID:             transfer.ID,
			IdempotencyKey: transfer.IdempotencyKey,
			FromWalletID:   transfer.FromWalletID,
			ToWalletID:     transfer.ToWalletID,
			Amount:         transfer.Amount,
			Status:         string(transfer.Status),
			Reason:         transfer.FailureReason,
			CreatedAt:      transfer.CreatedAt,
			UpdatedAt:      transfer.UpdatedAt,
		}

		status := http.StatusOK
		if created {
			status = http.StatusCreated
		}
		writeJSON(w, status, resp)
	}
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, errorResponse{Error: message})
}
