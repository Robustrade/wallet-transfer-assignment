package domain

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"
)

func validRequest() TransferRequest {
	return TransferRequest{
		IdempotencyKey: "abc123",
		FromWalletID:   "wallet_1",
		ToWalletID:     "wallet_2",
		Amount:         100,
	}
}

func TestTransferRequest_Validate(t *testing.T) {
	bigMetadata := map[string]string{}
	for i := range MaxMetadataKeys {
		bigMetadata[fmt.Sprintf("k%02d", i)] = strings.Repeat("v", 300) // 20 x ~310 bytes > 4096
	}
	tooManyKeys := map[string]string{}
	for i := range MaxMetadataKeys + 1 {
		tooManyKeys[fmt.Sprintf("k%d", i)] = "v"
	}

	tests := []struct {
		name     string
		mutate   func(*TransferRequest)
		wantCode string // "" means valid
	}{
		{"minimal valid request", func(*TransferRequest) {}, ""},
		{"amount of one", func(r *TransferRequest) { r.Amount = 1 }, ""},
		{"max int64 amount", func(r *TransferRequest) { r.Amount = math.MaxInt64 }, ""},
		{"asserted currency", func(r *TransferRequest) { r.Currency = "USD" }, ""},
		{"metadata within limits", func(r *TransferRequest) { r.Metadata = map[string]string{"orderId": "ord_789"} }, ""},
		{"unicode key", func(r *TransferRequest) { r.IdempotencyKey = "clé-é-🙂" }, ""},
		{"key at length limit", func(r *TransferRequest) { r.IdempotencyKey = strings.Repeat("k", MaxIdempotencyKeyLen) }, ""},

		{"zero amount", func(r *TransferRequest) { r.Amount = 0 }, CodeInvalidAmount},
		{"negative amount", func(r *TransferRequest) { r.Amount = -1 }, CodeInvalidAmount},
		{"missing key", func(r *TransferRequest) { r.IdempotencyKey = "" }, CodeMissingIdempotencyKey},
		{"blank key", func(r *TransferRequest) { r.IdempotencyKey = "   " }, CodeInvalidIdempotencyKey},
		{"key too long", func(r *TransferRequest) { r.IdempotencyKey = strings.Repeat("k", MaxIdempotencyKeyLen+1) }, CodeInvalidIdempotencyKey},
		{"key with newline", func(r *TransferRequest) { r.IdempotencyKey = "abc\n123" }, CodeInvalidIdempotencyKey},
		{"key with NUL", func(r *TransferRequest) { r.IdempotencyKey = "abc\x00" }, CodeInvalidIdempotencyKey},
		{"key with invalid UTF-8", func(r *TransferRequest) { r.IdempotencyKey = "abc\xff" }, CodeInvalidIdempotencyKey},
		{"missing from", func(r *TransferRequest) { r.FromWalletID = "" }, CodeInvalidWalletID},
		{"bad to", func(r *TransferRequest) { r.ToWalletID = "wallet 2" }, CodeInvalidWalletID},
		{"same wallet", func(r *TransferRequest) { r.ToWalletID = r.FromWalletID }, CodeSameWallet},
		{"lower-case currency", func(r *TransferRequest) { r.Currency = "usd" }, CodeInvalidCurrency},
		{"too many metadata keys", func(r *TransferRequest) { r.Metadata = tooManyKeys }, CodeInvalidMetadata},
		{"empty metadata key", func(r *TransferRequest) { r.Metadata = map[string]string{"": "x"} }, CodeInvalidMetadata},
		{"metadata key too long", func(r *TransferRequest) {
			r.Metadata = map[string]string{strings.Repeat("k", MaxMetadataKeyLen+1): "x"}
		}, CodeInvalidMetadata},
		{"metadata value too long", func(r *TransferRequest) {
			r.Metadata = map[string]string{"note": strings.Repeat("v", MaxMetadataValueLen+1)}
		}, CodeInvalidMetadata},
		{"metadata over the byte limit", func(r *TransferRequest) { r.Metadata = bigMetadata }, CodeInvalidMetadata},
		{"NUL in a metadata value", func(r *TransferRequest) { r.Metadata = map[string]string{"note": "a\x00b"} }, CodeInvalidMetadata},
		{"newline in a metadata value is fine", func(r *TransferRequest) { r.Metadata = map[string]string{"note": "line 1\nline 2"} }, ""},
		// Compact JSON is 4,089 bytes, but Postgres stores it as {"key00": "vvv...", ...},
		// which is 4,104 bytes and over the DB CHECK. The app must measure the same way.
		{"metadata over the limit only as Postgres prints it", func(r *TransferRequest) { r.Metadata = eightLongValues() }, CodeInvalidMetadata},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := validRequest()
			tt.mutate(&r)
			err := r.Validate()
			if tt.wantCode == "" {
				if err != nil {
					t.Fatalf("expected valid, got %v", err)
				}
				return
			}
			var ve *ValidationError
			if !errors.As(err, &ve) {
				t.Fatalf("expected *ValidationError with code %s, got %v", tt.wantCode, err)
			}
			if ve.Code != tt.wantCode {
				t.Fatalf("code = %s, want %s (%s)", ve.Code, tt.wantCode, ve.Message)
			}
		})
	}
}

func eightLongValues() map[string]string {
	m := map[string]string{}
	for i := range 8 {
		m[fmt.Sprintf("key%02d", i)] = strings.Repeat("v", MaxMetadataValueLen)
	}
	return m
}
