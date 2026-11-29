package handler

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"

	"github.com/shailendra3223/wallet-transfer-assignment/internal/domain"
	"github.com/shailendra3223/wallet-transfer-assignment/internal/service"
)

const maxTransferRequestBytes = 1 << 20
const invalidIdempotencyKeyMessage = "idempotencyKey must be non-blank, contain no NUL, and be at most 255 UTF-8 bytes"

type TransferCreator interface {
	CreateTransfer(context.Context, domain.TransferRequest) (service.Result, error)
}

type TransferHandler struct {
	transferService TransferCreator
	logger          *slog.Logger
}

type apiError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type errorResponse struct {
	Error apiError `json:"error"`
}

func NewTransferHandler(transferService TransferCreator, logger *slog.Logger) *TransferHandler {
	if logger == nil {
		logger = slog.Default()
	}
	return &TransferHandler{
		transferService: transferService,
		logger:          logger,
	}
}

func (h *TransferHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		h.writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "only POST is supported")
		return
	}

	request, err := decodeTransferRequest(w, r)
	if err != nil {
		var maxBytesError *http.MaxBytesError
		if errors.As(err, &maxBytesError) {
			h.writeError(w, r, http.StatusRequestEntityTooLarge, "REQUEST_TOO_LARGE", "request body exceeds the allowed size")
			return
		}
		if errors.Is(err, errMultipleJSONDocuments) {
			h.writeError(w, r, http.StatusBadRequest, "MULTIPLE_JSON_DOCUMENTS", "request body must contain one JSON document")
			return
		}
		h.writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "request body must be a valid transfer JSON document")
		return
	}

	if err := request.ValidateIdempotencyKey(); err != nil {
		h.writeError(w, r, http.StatusBadRequest, "INVALID_IDEMPOTENCY_KEY", invalidIdempotencyKeyMessage)
		return
	}

	result, err := h.transferService.CreateTransfer(r.Context(), request)
	if err != nil {
		if errors.Is(err, domain.ErrInvalidIdempotencyKey) {
			h.writeError(w, r, http.StatusBadRequest, "INVALID_IDEMPOTENCY_KEY", invalidIdempotencyKeyMessage)
			return
		}
		h.logger.ErrorContext(r.Context(), "transfer processing failed", "error", err)
		h.writeError(
			w,
			r,
			http.StatusServiceUnavailable,
			"TRANSFER_RESULT_UNAVAILABLE",
			"transfer outcome could not be confirmed; retry using the same idempotency key",
		)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(result.StatusCode)
	if _, err := w.Write(result.Body); err != nil {
		h.logger.ErrorContext(r.Context(), "write transfer response failed", "error", err)
	}
	h.logger.InfoContext(r.Context(), "transfer request completed",
		"status_code", result.StatusCode,
		"idempotency_replay", result.Replayed,
	)
}

var errMultipleJSONDocuments = errors.New("multiple JSON documents in request body")

func decodeTransferRequest(w http.ResponseWriter, r *http.Request) (domain.TransferRequest, error) {
	var request domain.TransferRequest
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxTransferRequestBytes))
	if err := decoder.Decode(&request); err != nil {
		return domain.TransferRequest{}, err
	}

	var trailing json.RawMessage
	if err := decoder.Decode(&trailing); err != io.EOF {
		if err == nil {
			return domain.TransferRequest{}, errMultipleJSONDocuments
		}
		return domain.TransferRequest{}, err
	}
	return request, nil
}

func (h *TransferHandler) writeError(w http.ResponseWriter, r *http.Request, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(errorResponse{
		Error: apiError{Code: code, Message: message},
	}); err != nil {
		h.logger.ErrorContext(r.Context(), "write API error response failed", "error", err)
	}
}
