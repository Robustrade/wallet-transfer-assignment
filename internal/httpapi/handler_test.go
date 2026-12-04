package httpapi

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/RahulN12/wallet-transfer-assignment/internal/domain"
)

type creatorFunc func(context.Context, domain.Request) (domain.Result, error)

func (f creatorFunc) Create(ctx context.Context, r domain.Request) (domain.Result, error) {
	return f(ctx, r)
}

func TestValidationBeforeService(t *testing.T) {
	valid := `{"idempotencyKey":"k","fromWalletId":"a","toWalletId":"b","amount":1}`
	for _, tc := range []struct {
		name, body, contentType string
		status                  int
	}{
		{"invalid json", "{", "application/json", 400}, {"unknown field", strings.TrimSuffix(valid, "}") + `,"extra":1}`, "application/json", 400},
		{"trailing json", valid + ` {}`, "application/json", 400}, {"fraction", strings.Replace(valid, ":1}", ":1.1}", 1), "application/json", 400},
		{"null", "null", "application/json", 400}, {"overflow", strings.Replace(valid, ":1}", ":9223372036854775808}", 1), "application/json", 400},
		{"missing fields", "{}", "application/json", 400}, {"wrong media type", valid, "text/plain", 415},
		{"too large", strings.Repeat(" ", 4097) + valid, "application/json", 413},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := New(creatorFunc(func(context.Context, domain.Request) (domain.Result, error) {
				t.Fatal("called service for invalid request")
				return domain.Result{}, nil
			}), slog.New(slog.NewTextHandler(io.Discard, nil)))
			req := httptest.NewRequest("POST", "/transfers", strings.NewReader(tc.body))
			req.Header.Set("Content-Type", tc.contentType)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
			if w.Code != tc.status {
				t.Fatalf("got %d: %s", w.Code, w.Body.String())
			}
		})
	}
}

func TestResponseMapping(t *testing.T) {
	for _, tc := range []struct {
		name   string
		err    error
		status int
		code   string
	}{
		{"success", nil, 201, "PROCESSED"}, {"conflict", domain.ErrConflict, 409, "idempotency_conflict"},
		{"timeout", context.DeadlineExceeded, 503, "temporarily_unavailable"},
		{"internal", errors.New("password=private database detail"), 500, "internal_error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := New(creatorFunc(func(context.Context, domain.Request) (domain.Result, error) {
				return domain.Result{Status: 201, Body: []byte(`{"status":"PROCESSED"}`)}, tc.err
			}), slog.New(slog.NewTextHandler(io.Discard, nil)))
			req := httptest.NewRequest(http.MethodPost, "/transfers", strings.NewReader(`{"idempotencyKey":"k","fromWalletId":"a","toWalletId":"b","amount":1}`))
			req.Header.Set("Content-Type", "application/json; charset=utf-8")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
			if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.code) || strings.Contains(w.Body.String(), "private") {
				t.Fatalf("unexpected response %d: %s", w.Code, w.Body.String())
			}
			if w.Header().Get("X-Request-ID") == "" || w.Header().Get("Content-Type") != "application/json" {
				t.Fatal("missing response headers")
			}
		})
	}
}

func TestRouting(t *testing.T) {
	h := New(creatorFunc(func(context.Context, domain.Request) (domain.Result, error) {
		t.Fatal("unexpected service call")
		return domain.Result{}, nil
	}), slog.New(slog.NewTextHandler(io.Discard, nil)))
	for _, tc := range []struct {
		method, path string
		status       int
	}{{"GET", "/transfers", 405}, {"POST", "/missing", 404}} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, nil))
		if w.Code != tc.status {
			t.Fatalf("%s %s got %d", tc.method, tc.path, w.Code)
		}
	}
}
