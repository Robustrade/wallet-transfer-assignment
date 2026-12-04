package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode/utf8"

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

func TestMalformedUnicodeRejectedBeforeService(t *testing.T) {
	for _, field := range []string{"idempotencyKey", "fromWalletId", "toWalletId"} {
		for _, tc := range []struct{ name, value string }{
			{"invalid utf8", string([]byte{0xff})},
			{"overlong utf8", string([]byte{0xc0, 0xaf})},
			{"utf8 surrogate", string([]byte{0xed, 0xa0, 0x80})},
			{"high surrogate", `\ud800`},
			{"different high surrogate", `\ud801`},
			{"low surrogate", `\udc00`},
			{"reversed pair", `\udc00\ud800`},
			{"two high surrogates", `\ud800\ud801`},
			{"high then normal escape", `\ud800\u0041`},
			{"high then text", `\ud800x`},
			{"high then escaped backslash", `\ud800\\udc00`},
		} {
			t.Run(field+"/"+tc.name, func(t *testing.T) {
				body := `{"idempotencyKey":"k","fromWalletId":"a","toWalletId":"b","amount":1}`
				old := map[string]string{"idempotencyKey": "k", "fromWalletId": "a", "toWalletId": "b"}[field]
				body = strings.Replace(body, `"`+field+`":"`+old+`"`, `"`+field+`":"`+tc.value+`"`, 1)
				called := false
				h := New(creatorFunc(func(context.Context, domain.Request) (domain.Result, error) {
					called = true
					return domain.Result{Status: 201, Body: []byte(`{}`)}, nil
				}), slog.New(slog.NewTextHandler(io.Discard, nil)))
				req := httptest.NewRequest("POST", "/transfers", strings.NewReader(body))
				req.Header.Set("Content-Type", "application/json")
				w := httptest.NewRecorder()
				h.ServeHTTP(w, req)
				if w.Code != 400 || called {
					t.Fatalf("status=%d serviceCalled=%v body=%s", w.Code, called, w.Body.String())
				}
			})
		}
	}
}

func TestValidUnicodeIdentifiersPreserved(t *testing.T) {
	for _, tc := range []struct{ name, encoded, decoded string }{
		{"plain unicode", "clé-日本", "clé-日本"},
		{"surrogate pair", `\uD83D\uDE00`, "😀"},
		{"minimum pair", `\ud800\udc00`, "\U00010000"},
		{"maximum pair", `\udbff\udfff`, "\U0010ffff"},
		{"replacement rune literal", "�", "�"},
		{"replacement rune escaped", `\ufffd`, "�"},
		{"escaped backslash", `\\ud800`, `\ud800`},
		{"encoded backslash", `\u005cud800`, `\ud800`},
		{"quote and slash", `key\"\/value`, `key"/value`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			h := New(creatorFunc(func(_ context.Context, r domain.Request) (domain.Result, error) {
				called = true
				if r.Key != tc.decoded {
					t.Fatalf("decoded key %q want %q", r.Key, tc.decoded)
				}
				return domain.Result{Status: 201, Body: []byte(`{}`)}, nil
			}), slog.New(slog.NewTextHandler(io.Discard, nil)))
			req := httptest.NewRequest("POST", "/transfers", strings.NewReader(`{"idempotencyKey":"`+tc.encoded+`","fromWalletId":"a","toWalletId":"b","amount":1}`))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
			if w.Code != 201 || !called {
				t.Fatalf("status=%d serviceCalled=%v: %s", w.Code, called, w.Body.String())
			}
		})
	}
}

func FuzzValidJSONUnicode(f *testing.F) {
	for _, seed := range []string{`{"key":"\ud800"}`, `{"key":"\ud83d\ude00"}`, `"\\ud800"`, `"\ufffd"`, string([]byte{0xff}), `"\udc00"`, `"\ud800\u0041"`, `"\ud800\udc00"`, `"\ud800\""`, `"\ud800"` + strings.Repeat(" ", 10), `"\u0041"`} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 4096 {
			return
		}
		if validJSONUnicode(data) && (!utf8.Valid(data) || !json.Valid(data)) {
			t.Fatal("accepted invalid JSON/UTF-8")
		}
		// Every valid UTF-8 string marshaled by the standard library must remain valid,
		// including literal backslashes, replacement characters, and non-BMP runes.
		if utf8.Valid(data) {
			encoded, err := json.Marshal(string(data))
			if err != nil {
				t.Fatal(err)
			}
			if !validJSONUnicode(encoded) {
				t.Fatalf("rejected encoded valid text: %q", encoded)
			}
		}
	})
}

func TestDuplicateFieldsRejectedBeforeService(t *testing.T) {
	for _, field := range []string{"idempotencyKey", "fromWalletId", "toWalletId", "amount"} {
		for _, duplicate := range []string{field, strings.ToUpper(field), strings.ToUpper(field[:1]) + field[1:]} {
			for _, value := range []string{`null`, `99`, `"changed"`} {
				t.Run(field+"/"+duplicate+"/"+value, func(t *testing.T) {
					called := false
					h := New(creatorFunc(func(context.Context, domain.Request) (domain.Result, error) {
						called = true
						return domain.Result{Status: 201, Body: []byte(`{}`)}, nil
					}), slog.New(slog.NewTextHandler(io.Discard, nil)))
					body := `{"idempotencyKey":"k","fromWalletId":"a","toWalletId":"b","amount":1,"` + duplicate + `":` + value + `}`
					req := httptest.NewRequest("POST", "/transfers", strings.NewReader(body))
					req.Header.Set("Content-Type", "application/json")
					w := httptest.NewRecorder()
					h.ServeHTTP(w, req)
					if w.Code != 400 || called {
						t.Fatalf("status=%d serviceCalled=%v", w.Code, called)
					}
				})
			}
		}
	}
	for _, duplicate := range []string{`\u0061mount`, `\u0041MOUNT`, `idempotency\u212aey`} {
		t.Run("escaped/"+duplicate, func(t *testing.T) {
			called := false
			h := New(creatorFunc(func(context.Context, domain.Request) (domain.Result, error) {
				called = true
				return domain.Result{Status: 201, Body: []byte(`{}`)}, nil
			}), slog.New(slog.NewTextHandler(io.Discard, nil)))
			req := httptest.NewRequest("POST", "/transfers", strings.NewReader(`{"idempotencyKey":"k","fromWalletId":"a","toWalletId":"b","amount":1,"`+duplicate+`":null}`))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
			if w.Code != 400 || called {
				t.Fatalf("status=%d serviceCalled=%v", w.Code, called)
			}
		})
	}
}
