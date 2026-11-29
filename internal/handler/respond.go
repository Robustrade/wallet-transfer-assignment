package handler

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/api"
)

// ReplayedHeader marks a response served from a stored idempotency record.
const ReplayedHeader = "Idempotent-Replayed"

// writeJSON writes v as the response body. Bodies are encoded with
// json.Marshal (no trailing newline), the same way the service encodes the
// responses it stores, so a live response and its replay are identical.
func writeJSON(w http.ResponseWriter, status int, contentType string, v any) {
	body, err := json.Marshal(v)
	if err != nil {
		status, contentType = http.StatusInternalServerError, api.ProblemContentType
		body, _ = json.Marshal(api.NewProblem(status, api.CodeInternalError, ""))
	}
	writeBody(w, status, contentType, body)
}

func writeBody(w http.ResponseWriter, status int, contentType string, body []byte) {
	w.Header().Set("Content-Type", contentType)
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

func writeProblem(w http.ResponseWriter, p api.Problem) {
	writeJSON(w, p.Status, api.ProblemContentType, p)
}

// writeError logs and writes err as a problem document.
func writeError(w http.ResponseWriter, r *http.Request, log *slog.Logger, err error) {
	p := errorProblem(err)
	if p.Status == http.StatusServiceUnavailable {
		w.Header().Set("Retry-After", "1")
	}
	switch {
	case errors.Is(r.Context().Err(), context.Canceled):
		// Nobody is listening. The transaction was canceled; unless COMMIT had
		// already been sent, it rolled back. A retry with the same key is safe.
		log.InfoContext(r.Context(), "client went away", "method", r.Method, "path", r.URL.Path)
	case p.Status >= 500:
		log.ErrorContext(r.Context(), "request failed", "method", r.Method, "path", r.URL.Path, "status", p.Status, "error", err)
	}
	writeProblem(w, p)
}
