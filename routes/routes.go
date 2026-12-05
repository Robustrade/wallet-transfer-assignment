package routes

import (
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"net/http"
	"runtime/debug"
	"time"

	"wallet/entity/deps"
	"wallet/routes/handler"
	"wallet/routes/handler/transfer"
)

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	if r.status != 0 {
		return
	}
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.WriteHeader(http.StatusOK)
	}
	return r.ResponseWriter.Write(b)
}

func New(service deps.TransactionRunner, log *slog.Logger) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /transfers", transfer.Transfer(service, log))

	return withRequestLoggingAndRecovery(mux, log)
}

func withRequestLoggingAndRecovery(next http.Handler, log *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestID, err := generateRequestID()
		if err != nil {
			http.Error(w, "request ID unavailable", http.StatusInternalServerError)
			return
		}

		w.Header().Set("X-Request-ID", requestID)
		rec := &statusRecorder{ResponseWriter: w}
		start := time.Now()

		defer func() {
			if recovered := recover(); recovered != nil {
				log.Error(
					"panic",
					"request_id", requestID,
					"cause", recovered,
					"stack", string(debug.Stack()),
				)
				if rec.status == 0 {
					transfer.WriteJSON(rec, http.StatusInternalServerError, handler.ErrorResponse{
						Code: "INTERNAL_ERROR",
					})
				}
			}

			status := rec.status
			if status == 0 {
				status = http.StatusOK
			}

			log.Info(
				"request",
				"request_id", requestID,
				"route", r.Pattern,
				"method", r.Method,
				"status", status,
				"duration_ms", time.Since(start).Milliseconds(),
			)
		}()

		next.ServeHTTP(rec, r)
	})
}

func generateRequestID() (string, error) {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(id[:]), nil
}
