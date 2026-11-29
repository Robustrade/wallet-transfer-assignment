package handler

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/api"
	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/domain"
	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/service"
)

// TransferCreator is the part of the service the write endpoint needs.
type TransferCreator interface {
	CreateTransfer(ctx context.Context, req domain.TransferRequest) (service.Result, error)
}

// Handler serves the HTTP API.
type Handler struct {
	transfers TransferCreator
	log       *slog.Logger
}

// New returns a handler. A nil logger discards logs.
func New(transfers TransferCreator, log *slog.Logger) *Handler {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Handler{transfers: transfers, log: log}
}

// Routes returns the API's router. Method-less patterns registered next to
// the method-specific ones turn wrong methods and unknown paths into
// problem documents instead of the mux's plain-text defaults.
func (h *Handler) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /transfers", h.createTransfer)
	mux.HandleFunc("/transfers", methodNotAllowed(http.MethodPost))
	mux.HandleFunc("/", notFound)
	return mux
}

// createTransfer handles POST /transfers.
func (h *Handler) createTransfer(w http.ResponseWriter, r *http.Request) {
	req, err := decodeTransferRequest(w, r)
	if err != nil {
		writeError(w, r, h.log, err)
		return
	}
	res, err := h.transfers.CreateTransfer(r.Context(), req)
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
