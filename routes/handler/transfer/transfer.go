package transfer

import (
	"encoding/json"
	"log/slog"
	"net/http"

	"wallet/entity"
	"wallet/entity/deps"
	"wallet/routes/handler"
)

func (r TransferRequest) toEntity() entity.TransferRequestInput {
	return entity.TransferRequestInput{
		IdempotencyKey: r.IdempotencyKey,
		FromWalletId:   r.FromWalletId,
		ToWalletId:     r.ToWalletId,
		Amount:         r.Amount,
	}
}

type TransferRequest struct {
	IdempotencyKey string `json:"idempotencyKey"`
	FromWalletId   string `json:"fromWalletId"`
	ToWalletId     string `json:"toWalletId"`
	Amount         int64  `json:"amount"`
}

type TransferResponse struct {
	TransferId   string                  `json:"transferId"`
	FromWalletId string                  `json:"fromWalletId"`
	ToWalletId   string                  `json:"toWalletId"`
	Amount       int64                   `json:"amount"`
	Status       entity.DBTransferStatus `json:"status"`
	FailureCode  string                  `json:"failureCode,omitempty"`
}

func WriteJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func Transfer(service deps.TransactionRunner, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		log := logger.With("request_id", w.Header().Get("X-Request-ID"))

		req, err := handler.DecodeJSON[TransferRequest](w, r.Body)
		if err != nil {
			WriteJSON(w, http.StatusBadRequest, handler.ErrorResponse{Code: "INVALID_REQUEST"})
			return
		}

		meta, err := service.Create(r.Context(), req.toEntity())
		if err != nil {
			status, code := handler.MapToHttpError(err)
			if status >= http.StatusInternalServerError {
				log.Error("transfer request failed", "code", code, "cause", err)
			}
			WriteJSON(w, status, handler.ErrorResponse{Code: code})
			return
		}

		status := http.StatusCreated
		if meta.Status == entity.TransferFailed {
			status = http.StatusUnprocessableEntity
		}

		log.Info(
			"transfer result",
			"transfer_id", meta.TransferId,
			"status", meta.Status,
			"failure_code", meta.FailureCode,
			"replayed", meta.Replayed,
		)

		WriteJSON(w, status, mapToTransferResponse(meta))
	}
}
