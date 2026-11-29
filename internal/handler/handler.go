package handler

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/api"
	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/domain"
	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/service"
)

// Service is what the handler needs from the service layer.
type Service interface {
	CreateTransfer(ctx context.Context, req domain.TransferRequest) (service.Result, error)
	GetWallet(ctx context.Context, id domain.WalletID) (*domain.Wallet, error)
	GetTransfer(ctx context.Context, id string) (*domain.Transfer, error)
}

// Handler serves the HTTP API.
type Handler struct {
	svc Service
	log *slog.Logger
}

// New returns a handler. A nil logger discards logs.
func New(svc Service, log *slog.Logger) *Handler {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Handler{svc: svc, log: log}
}

// Routes returns the API's router. Method-less patterns registered next to
// the method-specific ones turn wrong methods and unknown paths into
// problem documents instead of the mux's plain-text defaults.
func (h *Handler) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /transfers", h.createTransfer)
	mux.HandleFunc("/transfers", methodNotAllowed(http.MethodPost))
	mux.HandleFunc("GET /transfers/{id}", h.getTransfer)
	mux.HandleFunc("/transfers/{id}", methodNotAllowed(http.MethodGet))
	mux.HandleFunc("GET /wallets/{id}", h.getWallet)
	mux.HandleFunc("/wallets/{id}", methodNotAllowed(http.MethodGet))
	mux.HandleFunc("/", notFound)
	return mux
}

// getWallet handles GET /wallets/{id}.
func (h *Handler) getWallet(w http.ResponseWriter, r *http.Request) {
	wallet, err := h.svc.GetWallet(r.Context(), domain.WalletID(r.PathValue("id")))
	if err != nil {
		writeError(w, r, h.log, err)
		return
	}
	writeJSON(w, http.StatusOK, "application/json", api.FromWallet(wallet))
}

// getTransfer handles GET /transfers/{id}.
func (h *Handler) getTransfer(w http.ResponseWriter, r *http.Request) {
	tr, err := h.svc.GetTransfer(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, r, h.log, err)
		return
	}
	writeJSON(w, http.StatusOK, "application/json", api.FromTransfer(tr))
}

// createTransfer handles POST /transfers.
func (h *Handler) createTransfer(w http.ResponseWriter, r *http.Request) {
	req, err := decodeTransferRequest(w, r)
	if err != nil {
		writeError(w, r, h.log, err)
		return
	}
	res, err := h.svc.CreateTransfer(r.Context(), req)
	if err != nil {
		writeError(w, r, h.log, err)
		return
	}
	writeResult(w, res)
}

// writeResult writes a service result unchanged: the body is the exact
// bytes that were stored for replay.
func writeResult(w http.ResponseWriter, res service.Result) {
	contentType := "application/json"
	if res.Status >= 400 {
		contentType = api.ProblemContentType
	}
	if res.Replayed {
		w.Header().Set(ReplayedHeader, "true")
	}
	writeBody(w, res.Status, contentType, res.Body)
}

func methodNotAllowed(allowed ...string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		for _, m := range allowed {
			w.Header().Add("Allow", m)
		}
		writeProblem(w, api.NewProblem(http.StatusMethodNotAllowed, api.CodeMethodNotAllowed, r.Method+" is not supported here"))
	}
}

func notFound(w http.ResponseWriter, r *http.Request) {
	writeProblem(w, api.NewProblem(http.StatusNotFound, api.CodeNotFound, "no route for "+r.URL.Path))
}
