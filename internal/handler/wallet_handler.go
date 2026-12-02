package handler

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/mattn/go-sqlite3"

	"wallet-transfer-service/internal/repository"
)

type createWalletRequest struct {
	ID      string `json:"id"`
	Balance int64  `json:"balance"`
}

type walletResponse struct {
	ID      string `json:"id"`
	Balance int64  `json:"balance"`
}

// NewCreateWalletHandler returns the POST /wallets handler. This is a
// minimal way to seed wallets for testing the transfer API; the
// assignment doesn't require wallet management, but transfers need
// wallets to already exist.
func NewCreateWalletHandler(conn *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}

		var req createWalletRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON body")
			return
		}
		if req.ID == "" {
			writeError(w, http.StatusBadRequest, "id is required")
			return
		}
		if req.Balance < 0 {
			writeError(w, http.StatusBadRequest, "balance must not be negative")
			return
		}

		err := repository.CreateWallet(r.Context(), conn, req.ID, req.Balance)
		if isUniqueConstraintErr(err) {
			writeError(w, http.StatusConflict, "wallet already exists")
			return
		}
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal error")
			return
		}

		writeJSON(w, http.StatusCreated, walletResponse{ID: req.ID, Balance: req.Balance})
	}
}

// NewGetWalletHandler returns the GET /wallets/{id} handler.
func NewGetWalletHandler(conn *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}

		id := r.PathValue("id")
		wallet, err := repository.GetWallet(r.Context(), conn, id)
		if errors.Is(err, repository.ErrWalletNotFound) {
			writeError(w, http.StatusNotFound, "wallet not found")
			return
		}
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal error")
			return
		}

		writeJSON(w, http.StatusOK, walletResponse{ID: wallet.ID, Balance: wallet.Balance})
	}
}

func isUniqueConstraintErr(err error) bool {
	var sqliteErr sqlite3.Error
	if errors.As(err, &sqliteErr) {
		return sqliteErr.ExtendedCode == sqlite3.ErrConstraintUnique
	}
	return false
}
