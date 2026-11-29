package handler

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/api"
)

// statusRecorder remembers the status code for the access log.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

// WithMiddleware wraps next with, from the outside in: an access log, panic
// recovery, and a per-request deadline that bounds the whole transfer
// transaction (lock waits included).
func WithMiddleware(next http.Handler, log *slog.Logger, requestTimeout time.Duration) http.Handler {
	return accessLog(log, recoverPanics(log, withTimeout(requestTimeout, next)))
}

func withTimeout(d time.Duration, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), d)
		defer cancel()
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func recoverPanics(log *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() { //nolint:contextcheck // logs with r.Context(); writing the problem needs no context
			if v := recover(); v != nil {
				if v == http.ErrAbortHandler { //nolint:errorlint // sentinel compared by identity, as net/http does
					panic(v)
				}
				log.ErrorContext(r.Context(), "panic", "method", r.Method, "path", r.URL.Path, "panic", v)
				writeProblem(w, api.NewProblem(http.StatusInternalServerError, api.CodeInternalError, ""))
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func accessLog(log *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		log.InfoContext(r.Context(), "request",
			"method", r.Method,
			"path", r.URL.Path,
			"status", rec.status,
			"duration_ms", time.Since(start).Milliseconds(),
			"replayed", rec.Header().Get(ReplayedHeader) == "true",
		)
	})
}
