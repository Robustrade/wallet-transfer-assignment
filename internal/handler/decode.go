// Package handler is the HTTP transport: it decodes and checks requests,
// calls the service and writes responses. It holds no business rules.
package handler

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/api"
	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/domain"
)

// MaxBodyBytes caps a request body.
const MaxBodyBytes = 1 << 20

// IdempotencyKeyHeader is the optional header form of the key (IETF draft).
const IdempotencyKeyHeader = "Idempotency-Key"

// requestError is a client error found before the service runs.
type requestError struct {
	status int
	code   string
	detail string
}

func (e *requestError) Error() string { return e.code + ": " + e.detail }

func badRequest(code, format string, args ...any) *requestError {
	return &requestError{status: http.StatusBadRequest, code: code, detail: fmt.Sprintf(format, args...)}
}

// transferBody mirrors the JSON body. Amount stays raw so we can insist on
// a JSON integer: encoding/json would accept "100" (a string) into a
// json.Number and 1e2 or 100.0 into an int64-compatible float.
type transferBody struct {
	IdempotencyKey string             `json:"idempotencyKey"`
	FromWalletID   string             `json:"fromWalletId"`
	ToWalletID     string             `json:"toWalletId"`
	Amount         json.RawMessage    `json:"amount"`
	Currency       string             `json:"currency"`
	Metadata       map[string]*string `json:"metadata"` // *string so a null value is seen, not read as ""
}

var jsonInteger = regexp.MustCompile(`^-?(0|[1-9][0-9]*)$`)

// decodeTransferRequest turns an HTTP request into a domain request.
// Field-level rules (lengths, formats, positivity) are left to
// domain.TransferRequest.Validate so they live in one place; this only
// enforces what is specific to the transport.
func decodeTransferRequest(w http.ResponseWriter, r *http.Request) (domain.TransferRequest, error) {
	if !isJSON(r.Header.Get("Content-Type")) {
		return domain.TransferRequest{}, &requestError{
			status: http.StatusUnsupportedMediaType, code: api.CodeUnsupportedMediaType,
			detail: "Content-Type must be application/json",
		}
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxBodyBytes))
	if err != nil {
		return domain.TransferRequest{}, decodeError(err)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()

	var body transferBody
	if err := dec.Decode(&body); err != nil {
		return domain.TransferRequest{}, decodeError(err)
	}
	var extra json.RawMessage
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		if err != nil {
			return domain.TransferRequest{}, decodeError(err)
		}
		return domain.TransferRequest{}, badRequest(api.CodeInvalidJSON, "unexpected data after the JSON object")
	}
	if err := checkFieldNames(raw); err != nil {
		return domain.TransferRequest{}, err
	}

	amount, err := parseAmount(body.Amount)
	if err != nil {
		return domain.TransferRequest{}, err
	}
	key, err := idempotencyKey(body.IdempotencyKey, r.Header.Get(IdempotencyKeyHeader))
	if err != nil {
		return domain.TransferRequest{}, err
	}
	metadata, err := metadataValues(body.Metadata)
	if err != nil {
		return domain.TransferRequest{}, err
	}
	return domain.TransferRequest{
		IdempotencyKey: key,
		FromWalletID:   domain.WalletID(body.FromWalletID),
		ToWalletID:     domain.WalletID(body.ToWalletID),
		Amount:         amount,
		Currency:       domain.Currency(body.Currency),
		Metadata:       metadata,
	}, nil
}

func isJSON(contentType string) bool {
	mediaType, _, err := mime.ParseMediaType(contentType)
	return err == nil && mediaType == "application/json"
}

func parseAmount(raw json.RawMessage) (int64, error) {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return 0, badRequest(domain.CodeInvalidAmount, "amount is required")
	}
	if !jsonInteger.MatchString(s) {
		return 0, badRequest(domain.CodeInvalidAmount, "amount must be a JSON integer in minor units, got %s", truncate(s, 40))
	}
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, badRequest(domain.CodeInvalidAmount, "amount is out of range")
	}
	return v, nil
}

// idempotencyKey reconciles the body field and the optional header.
func idempotencyKey(fromBody, fromHeader string) (string, error) {
	switch {
	case fromBody != "" && fromHeader != "" && fromBody != fromHeader:
		return "", badRequest(api.CodeIdempotencyKeyMismatch, "the Idempotency-Key header and idempotencyKey in the body differ")
	case fromBody != "":
		return fromBody, nil
	default:
		return fromHeader, nil // "" is reported by domain validation as missing
	}
}

var fieldCodes = map[string]string{
	"idempotencyKey": domain.CodeInvalidIdempotencyKey,
	"fromWalletId":   domain.CodeInvalidWalletID,
	"toWalletId":     domain.CodeInvalidWalletID,
	"currency":       domain.CodeInvalidCurrency,
	"metadata":       domain.CodeInvalidMetadata,
}

func decodeError(err error) error {
	var tooLarge *http.MaxBytesError
	var syntax *json.SyntaxError
	var wrongType *json.UnmarshalTypeError
	switch {
	case errors.As(err, &tooLarge):
		return &requestError{
			status: http.StatusRequestEntityTooLarge, code: api.CodePayloadTooLarge,
			detail: fmt.Sprintf("request body exceeds %d bytes", MaxBodyBytes),
		}
	case errors.Is(err, io.EOF):
		return badRequest(api.CodeInvalidJSON, "request body is empty")
	case errors.As(err, &syntax), errors.Is(err, io.ErrUnexpectedEOF):
		return badRequest(api.CodeInvalidJSON, "request body is not valid JSON")
	case errors.As(err, &wrongType):
		field := strings.SplitN(wrongType.Field, ".", 2)[0]
		code, ok := fieldCodes[field]
		if !ok {
			code = api.CodeInvalidJSON
		}
		return badRequest(code, "%s must be %s", wrongType.Field, describe(wrongType.Type.String()))
	case strings.HasPrefix(err.Error(), "json: unknown field "):
		return badRequest(api.CodeInvalidJSON, "unknown field %s", strings.TrimPrefix(err.Error(), "json: unknown field "))
	default:
		return badRequest(api.CodeInvalidJSON, "request body could not be decoded")
	}
}

func describe(goType string) string {
	switch goType {
	case "string":
		return "a string"
	case "map[string]string":
		return "an object of string values"
	default:
		return "of type " + goType
	}
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

// metadataValues rejects null values inside metadata. encoding/json would
// otherwise turn {"note":null} into {"note":""}, silently changing the
// value and giving null and "" the same request fingerprint. A top-level
// "metadata": null is still allowed and means no metadata.
func metadataValues(m map[string]*string) (map[string]string, error) {
	if m == nil {
		return nil, nil
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		if v == nil {
			return nil, badRequest(domain.CodeInvalidMetadata, "metadata value for %q must be a string, not null", k)
		}
		out[k] = *v
	}
	return out, nil
}

// bodyFields are the exact JSON names transferBody accepts.
var bodyFields = map[string]bool{
	"idempotencyKey": true, "fromWalletId": true, "toWalletId": true,
	"amount": true, "currency": true, "metadata": true,
}

// checkFieldNames rejects what encoding/json lets through silently: a
// field name in another case ("AMOUNT" fills Amount) and a repeated field
// or metadata key (the last one wins). Either lets two readers of the same
// body, say an audit log and this service, see different values. raw has
// already decoded successfully as one JSON object.
func checkFieldNames(raw []byte) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if _, err := dec.Token(); err != nil { // {
		return decodeError(err)
	}
	seen := map[string]bool{}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return decodeError(err)
		}
		name, _ := tok.(string)
		switch {
		case !bodyFields[name]:
			return badRequest(api.CodeInvalidJSON, "unknown field %q (field names are case-sensitive)", name)
		case seen[name]:
			return badRequest(api.CodeInvalidJSON, "field %q appears more than once", name)
		}
		seen[name] = true
		if name == "metadata" {
			if err := checkMetadataKeys(dec); err != nil {
				return err
			}
			continue
		}
		var skip json.RawMessage
		if err := dec.Decode(&skip); err != nil {
			return decodeError(err)
		}
	}
	return nil
}

// checkMetadataKeys consumes the metadata value and rejects a key that
// appears twice. A null or non-object value was already handled by the
// typed decode.
func checkMetadataKeys(dec *json.Decoder) error {
	tok, err := dec.Token()
	if err != nil {
		return decodeError(err)
	}
	if d, ok := tok.(json.Delim); !ok || d != '{' {
		return nil // null: nothing more to read
	}
	seen := map[string]bool{}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return decodeError(err)
		}
		k, _ := tok.(string)
		if seen[k] {
			return badRequest(domain.CodeInvalidMetadata, "metadata key %q appears more than once", k)
		}
		seen[k] = true
		var skip json.RawMessage
		if err := dec.Decode(&skip); err != nil {
			return decodeError(err)
		}
	}
	_, err = dec.Token() // }
	if err != nil {
		return decodeError(err)
	}
	return nil
}
