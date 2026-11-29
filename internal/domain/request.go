package domain

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Limits on client-supplied fields. They match the database constraints
// in migrations, so a request that passes here cannot fail a CHECK later.
const (
	MaxIdempotencyKeyLen = 255
	MaxMetadataKeys      = 20
	MaxMetadataKeyLen    = 40
	MaxMetadataValueLen  = 500
	MaxMetadataBytes     = 4096 // size as jsonb::text, exactly what the DB CHECK measures
)

// Validation error codes. The HTTP layer returns them unchanged as the
// problem "code" member, so clients can branch on them.
const (
	CodeInvalidAmount         = "invalid_amount"
	CodeInvalidWalletID       = "invalid_wallet_id"
	CodeInvalidCurrency       = "invalid_currency"
	CodeSameWallet            = "same_wallet"
	CodeMissingIdempotencyKey = "missing_idempotency_key"
	CodeInvalidIdempotencyKey = "invalid_idempotency_key"
	CodeInvalidMetadata       = "invalid_metadata"
)

// ValidationError describes the first problem found in a request.
type ValidationError struct {
	Code    string
	Message string
}

func (e *ValidationError) Error() string { return e.Code + ": " + e.Message }

func invalid(code, format string, args ...any) *ValidationError {
	return &ValidationError{Code: code, Message: fmt.Sprintf(format, args...)}
}

// TransferRequest is a decoded POST /transfers body.
type TransferRequest struct {
	IdempotencyKey string
	FromWalletID   WalletID
	ToWalletID     WalletID
	Amount         int64
	Currency       Currency // optional assertion; "" when not sent
	Metadata       map[string]string
}

// Validate returns a *ValidationError for the first invalid field, or nil.
func (r TransferRequest) Validate() error {
	if err := validateIdempotencyKey(r.IdempotencyKey); err != nil {
		return err
	}
	if !r.FromWalletID.Valid() {
		return invalid(CodeInvalidWalletID, "fromWalletId must match ^[A-Za-z0-9_-]{1,64}$")
	}
	if !r.ToWalletID.Valid() {
		return invalid(CodeInvalidWalletID, "toWalletId must match ^[A-Za-z0-9_-]{1,64}$")
	}
	if r.FromWalletID == r.ToWalletID {
		return invalid(CodeSameWallet, "fromWalletId and toWalletId must differ")
	}
	if _, err := NewAmount(r.Amount); err != nil {
		return invalid(CodeInvalidAmount, "amount must be a positive integer in minor units")
	}
	if r.Currency != "" && !r.Currency.Valid() {
		return invalid(CodeInvalidCurrency, "currency must be a three-letter upper-case ISO-4217 code")
	}
	return validateMetadata(r.Metadata)
}

func validateIdempotencyKey(key string) error {
	if key == "" {
		return invalid(CodeMissingIdempotencyKey, "idempotencyKey is required in the body or the Idempotency-Key header")
	}
	if !utf8.ValidString(key) {
		return invalid(CodeInvalidIdempotencyKey, "idempotencyKey must be valid UTF-8")
	}
	if n := utf8.RuneCountInString(key); n > MaxIdempotencyKeyLen {
		return invalid(CodeInvalidIdempotencyKey, "idempotencyKey is %d characters, the limit is %d", n, MaxIdempotencyKeyLen)
	}
	if strings.TrimSpace(key) == "" {
		return invalid(CodeInvalidIdempotencyKey, "idempotencyKey must not be blank")
	}
	if strings.IndexFunc(key, unicode.IsControl) >= 0 {
		return invalid(CodeInvalidIdempotencyKey, "idempotencyKey must not contain control characters")
	}
	return nil
}

func validateMetadata(m map[string]string) error {
	if len(m) > MaxMetadataKeys {
		return invalid(CodeInvalidMetadata, "metadata has %d keys, the limit is %d", len(m), MaxMetadataKeys)
	}
	for k, v := range m {
		if k == "" || utf8.RuneCountInString(k) > MaxMetadataKeyLen {
			return invalid(CodeInvalidMetadata, "metadata keys must be 1-%d characters", MaxMetadataKeyLen)
		}
		if strings.IndexFunc(k, unicode.IsControl) >= 0 {
			return invalid(CodeInvalidMetadata, "metadata key %q contains control characters", k)
		}
		if utf8.RuneCountInString(v) > MaxMetadataValueLen {
			return invalid(CodeInvalidMetadata, "metadata value for %q exceeds %d characters", k, MaxMetadataValueLen)
		}
		// Postgres text and JSONB cannot store NUL; without this check the
		// insert fails and the client sees a 500 instead of a 400.
		if strings.ContainsRune(v, 0) {
			return invalid(CodeInvalidMetadata, "metadata value for %q must not contain NUL characters", k)
		}
	}
	if n := MetadataTextLen(m); n > MaxMetadataBytes {
		return invalid(CodeInvalidMetadata, "metadata is %d bytes encoded, the limit is %d", n, MaxMetadataBytes)
	}
	return nil
}

// MetadataTextLen returns the size in bytes of m as PostgreSQL prints it
// with jsonb::text, which is what the transfers_metadata_size CHECK
// measures. That form differs from compact JSON: it has a space after
// every colon and comma, and it escapes fewer characters than
// encoding/json. Measuring the same way means a request that passes here
// cannot fail the CHECK with a 500.
func MetadataTextLen(m map[string]string) int {
	n := 2 // {}
	for k, v := range m {
		n += pgJSONStringLen(k) + 2 + pgJSONStringLen(v) // "k": "v"
	}
	if len(m) > 1 {
		n += 2 * (len(m) - 1) // ", " between pairs
	}
	return n
}

// pgJSONStringLen mirrors escape_json in PostgreSQL: quotes, a two-byte
// escape for " \ \b \f \n \r \t, \u00XX for other control bytes, and every
// other byte (including multi-byte UTF-8) unchanged.
func pgJSONStringLen(s string) int {
	n := 2
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '"', '\\', '\b', '\f', '\n', '\r', '\t':
			n += 2
		default:
			if c < 0x20 {
				n += 6
			} else {
				n++
			}
		}
	}
	return n
}
