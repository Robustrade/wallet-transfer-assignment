package handler

import (
	"database/sql"
	"errors"
	"net/http"

	"wallet-transfer-service/internal/repository"
)

type walletResponse struct {
	ID      string `json:"id"`
	Balance int64  `json:"balance"`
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
