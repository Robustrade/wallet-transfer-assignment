package handler

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"

	"github.com/vidyadharbusam/wallet-transfer-assignment/internal/domain"
	"github.com/vidyadharbusam/wallet-transfer-assignment/internal/repository"
	"github.com/vidyadharbusam/wallet-transfer-assignment/internal/service"
)

const maxRequestBody = 1 << 20

type API struct {
	transfers *service.TransferService
	wallets   *service.WalletService
	logger    *slog.Logger
}

func New(
	transfers *service.TransferService,
	wallets *service.WalletService,
	logger *slog.Logger,
) http.Handler {
	api := &API{transfers: transfers, wallets: wallets, logger: logger}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /transfers", api.createTransfer)
	mux.HandleFunc("POST /wallets", api.createWallet)
	mux.HandleFunc("GET /wallets/{id}", api.getWallet)
	mux.HandleFunc("GET /healthz", api.health)
	return mux
}

func (a *API) createTransfer(response http.ResponseWriter, request *http.Request) {
	var input service.TransferRequest
	if err := decodeJSON(response, request, &input); err != nil {
		writeError(response, http.StatusBadRequest, "INVALID_REQUEST", err.Error())
		return
	}

	result, err := a.transfers.CreateTransfer(request.Context(), input)
	if err != nil {
		if errors.Is(err, service.ErrInvalidRequest) {
			writeError(response, http.StatusBadRequest, "INVALID_REQUEST",
				"idempotencyKey, wallet IDs, and a positive amount are required")
			return
		}
		a.logger.Error("create transfer", "error", err)
		writeError(response, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE",
			"transfer could not be completed; retry with the same idempotency key")
		return
	}

	response.Header().Set("Content-Type", "application/json")
	if result.Replayed {
		response.Header().Set("Idempotent-Replayed", "true")
	}
	response.WriteHeader(result.HTTPStatus)
	_, _ = response.Write(result.Body)
}

func (a *API) createWallet(response http.ResponseWriter, request *http.Request) {
	var input struct {
		ID      string `json:"id"`
		Balance int64  `json:"balance"`
	}
	if err := decodeJSON(response, request, &input); err != nil {
		writeError(response, http.StatusBadRequest, "INVALID_REQUEST", err.Error())
		return
	}
	wallet := domain.Wallet{ID: input.ID, Balance: input.Balance}
	wallet, err := a.wallets.Create(request.Context(), wallet)
	switch {
	case errors.Is(err, service.ErrInvalidWallet):
		writeError(response, http.StatusBadRequest, "INVALID_WALLET",
			"wallet ID is required and balance must not be negative")
	case errors.Is(err, repository.ErrConflict):
		writeError(response, http.StatusConflict, "WALLET_EXISTS", "wallet already exists")
	case err != nil:
		a.logger.Error("create wallet", "error", err)
		writeError(response, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE",
			"wallet could not be created")
	default:
		writeJSON(response, http.StatusCreated, wallet)
	}
}

func (a *API) getWallet(response http.ResponseWriter, request *http.Request) {
	wallet, err := a.wallets.Get(request.Context(), request.PathValue("id"))
	switch {
	case errors.Is(err, service.ErrInvalidWallet):
		writeError(response, http.StatusBadRequest, "INVALID_WALLET", "wallet ID is required")
	case errors.Is(err, repository.ErrNotFound):
		writeError(response, http.StatusNotFound, "WALLET_NOT_FOUND", "wallet was not found")
	case err != nil:
		a.logger.Error("get wallet", "error", err)
		writeError(response, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE",
			"wallet could not be read")
	default:
		writeJSON(response, http.StatusOK, wallet)
	}
}

func (a *API) health(response http.ResponseWriter, _ *http.Request) {
	writeJSON(response, http.StatusOK, map[string]string{"status": "ok"})
}

func decodeJSON(response http.ResponseWriter, request *http.Request, destination any) error {
	request.Body = http.MaxBytesReader(response, request.Body, maxRequestBody)
	decoder := json.NewDecoder(request.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil {
		return err
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("request body must contain one JSON object")
		}
		return err
	}
	return nil
}

func writeError(response http.ResponseWriter, status int, code string, message string) {
	writeJSON(response, status, map[string]any{
		"error": map[string]string{"code": code, "message": message},
	})
}

func writeJSON(response http.ResponseWriter, status int, value any) {
	response.Header().Set("Content-Type", "application/json")
	response.WriteHeader(status)
	_ = json.NewEncoder(response).Encode(value)
}
