package httpapi

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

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
		raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
		var req domain.Request
		if err == nil {
			if !validJSONUnicode(raw) {
				err = errors.New("invalid JSON or Unicode")
			} else if err = rejectDuplicateFields(raw); err == nil {
				decoder := json.NewDecoder(bytes.NewReader(raw))
				decoder.DisallowUnknownFields()
				err = decoder.Decode(&req)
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

// encoding/json replaces malformed Unicode with U+FFFD, which can collapse
// distinct idempotency keys. Check the bounded raw document before decoding it.
func validJSONUnicode(data []byte) bool {
	if !utf8.Valid(data) || !json.Valid(data) {
		return false
	}
	for i := 0; i < len(data); i++ {
		if data[i] != '\\' {
			continue
		}
		i++ // Skip a non-Unicode escape, including an escaped backslash.
		if data[i] != 'u' {
			continue
		}
		// json.Valid guarantees four hex digits for each Unicode escape.
		code, _ := strconv.ParseUint(string(data[i+1:i+5]), 16, 16)
		i += 4
		if !utf16.IsSurrogate(rune(code)) {
			continue
		}
		// A high surrogate must be immediately followed by a low surrogate.
		if code >= 0xdc00 || i+6 >= len(data) || data[i+1] != '\\' || data[i+2] != 'u' {
			return false
		}
		low, _ := strconv.ParseUint(string(data[i+3:i+7]), 16, 16)
		if low < 0xdc00 || low > 0xdfff {
			return false
		}
		i += 6
	}
	return true
}

// The document is already syntax/Unicode validated. Inspect member names before
// decoding into a struct, where duplicate fields would otherwise overwrite values.
func rejectDuplicateFields(raw []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	opening, err := decoder.Token()
	if err != nil || opening != json.Delim('{') {
		return errors.New("request must be an object")
	}
	var seen []string
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return err
		}
		name, ok := token.(string)
		if !ok {
			return errors.New("invalid object member")
		}
		for _, previous := range seen {
			if strings.EqualFold(previous, name) {
				return errors.New("duplicate object member")
			}
		}
		seen = append(seen, name)
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return err
		}
	}
	return nil
}
