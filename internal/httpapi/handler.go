package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"time"

	"github.com/RahulN12/wallet-transfer-assignment/internal/domain"
	"github.com/RahulN12/wallet-transfer-assignment/internal/postgres"
)

// Creator lets transport tests exercise error mapping without a database.
type Creator interface {
	Create(context.Context, domain.Request) (domain.Result, error)
}

func New(service Creator, logger *slog.Logger) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /transfers", func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		requestID := rand.Text()
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Request-ID", requestID)
		code := http.StatusInternalServerError
		defer func() {
			logger.Info("transfer request", "request_id", requestID, "http_status", code, "duration_ms", time.Since(started).Milliseconds())
		}()
		respond := func(status int, body []byte) {
			code = status
			w.WriteHeader(status)
			if _, err := w.Write(body); err != nil {
				logger.Error("response delivery failed; retry with same key", "request_id", requestID)
			}
		}
		fail := func(status int, key, message string) {
			body, _ := json.Marshal(domain.Response{Error: &domain.ErrorInfo{Code: key, Message: message}})
			respond(status, append(body, '\n'))
		}
		mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || mediaType != "application/json" {
			fail(415, "unsupported_media_type", "Content-Type must be application/json")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()
		var req domain.Request
		err = decoder.Decode(&req)
		if err == nil {
			var extra any
			if tailErr := decoder.Decode(&extra); tailErr != io.EOF {
				if tailErr == nil {
					err = errors.New("trailing JSON")
				} else {
					err = tailErr
				}
			}
		}
		if err != nil {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				fail(413, "request_too_large", "body must not exceed 4096 bytes")
			} else {
				fail(400, "invalid_request", "body must be a single valid transfer object")
			}
			return
		}
		if err = req.Validate(); err != nil {
			fail(400, "invalid_request", err.Error())
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		result, err := service.Create(ctx, req)
		if err != nil {
			switch {
			case errors.Is(err, domain.ErrConflict):
				fail(409, "idempotency_conflict", domain.ErrConflict.Error())
			case postgres.Temporary(err):
				fail(503, "temporarily_unavailable", "retry the same request with the same idempotency key")
			default:
				// Deliberately omit raw errors: driver errors can include connection secrets or SQL values.
				logger.Error("transfer processing failed", "request_id", requestID, "error_type", "internal")
				fail(500, "internal_error", "could not confirm outcome; retry with the same idempotency key")
			}
			return
		}
		respond(result.Status, result.Body)
	})
	return mux
}
