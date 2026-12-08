package handler

import "net/http"

// NewRouter registers all routes. It uses Go 1.22 method-aware patterns.
func NewRouter(h *TransferHandler) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /transfers", h.Create)
	return mux
}
