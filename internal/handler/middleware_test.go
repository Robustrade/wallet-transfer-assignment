package handler

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/api"
)

func TestMiddleware_RecoversPanicsAsProblems(t *testing.T) {
	var logs bytes.Buffer
	h := WithMiddleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic("boom")
	}), slog.New(slog.NewJSONHandler(&logs, nil)), time.Second)

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/x", nil))

	var p api.Problem
	if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
		t.Fatal(err)
	}
	if rec.Code != 500 || p.Code != api.CodeInternalError || strings.Contains(rec.Body.String(), "boom") {
		t.Fatalf("got %d %s; want a 500 problem without the panic value", rec.Code, rec.Body)
	}
	if !strings.Contains(logs.String(), `"panic":"boom"`) || !strings.Contains(logs.String(), `"status":500`) {
		t.Fatalf("panic or access log missing: %s", logs.String())
	}
}

func TestMiddleware_SetsARequestDeadline(t *testing.T) {
	var remaining time.Duration
	h := WithMiddleware(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		deadline, ok := r.Context().Deadline()
		if !ok {
			t.Error("no deadline on the request context")
		}
		remaining = time.Until(deadline)
	}), slog.New(slog.DiscardHandler), 2*time.Second)

	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
	if remaining <= 0 || remaining > 2*time.Second {
		t.Fatalf("remaining = %v, want within (0, 2s]", remaining)
	}
}

func TestMiddleware_LogsReplays(t *testing.T) {
	var logs bytes.Buffer
	h := WithMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set(ReplayedHeader, "true")
		w.WriteHeader(http.StatusCreated)
	}), slog.New(slog.NewJSONHandler(&logs, nil)), time.Second)

	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/transfers", nil))
	if !strings.Contains(logs.String(), `"replayed":true`) || !strings.Contains(logs.String(), `"status":201`) {
		t.Fatalf("access log = %s", logs.String())
	}
}
