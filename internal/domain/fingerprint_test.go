package domain

import (
	"regexp"
	"testing"
)

func baseRequest() TransferRequest {
	return TransferRequest{
		IdempotencyKey: "abc123",
		FromWalletID:   "wallet_1",
		ToWalletID:     "wallet_2",
		Amount:         100,
		Metadata:       map[string]string{"a": "1", "b": "2"},
	}
}

func TestFingerprint_Format(t *testing.T) {
	got := Fingerprint(baseRequest())
	if !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(got) {
		t.Fatalf("fingerprint %q is not 64 hex chars", got)
	}
}

func TestFingerprint_SameMeaningSameHash(t *testing.T) {
	base := Fingerprint(baseRequest())
	tests := []struct {
		name   string
		mutate func(*TransferRequest)
	}{
		{"map built in a different insertion order", func(r *TransferRequest) {
			m := map[string]string{}
			m["b"] = "2"
			m["a"] = "1"
			r.Metadata = m
		}},
		{"different idempotency key (key is not part of the payload)", func(r *TransferRequest) { r.IdempotencyKey = "other" }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := baseRequest()
			tt.mutate(&r)
			if got := Fingerprint(r); got != base {
				t.Fatalf("hash changed: %s != %s", got, base)
			}
		})
	}
}

func TestFingerprint_NilAndEmptyMetadataAreEqual(t *testing.T) {
	a, b := baseRequest(), baseRequest()
	a.Metadata = nil
	b.Metadata = map[string]string{}
	if Fingerprint(a) != Fingerprint(b) {
		t.Fatal("absent metadata and {} must hash the same")
	}
}

func TestFingerprint_DifferentMeaningDifferentHash(t *testing.T) {
	base := Fingerprint(baseRequest())
	tests := []struct {
		name   string
		mutate func(*TransferRequest)
	}{
		{"amount", func(r *TransferRequest) { r.Amount = 101 }},
		{"source wallet", func(r *TransferRequest) { r.FromWalletID = "wallet_9" }},
		{"destination wallet", func(r *TransferRequest) { r.ToWalletID = "wallet_9" }},
		{"wallets swapped", func(r *TransferRequest) { r.FromWalletID, r.ToWalletID = r.ToWalletID, r.FromWalletID }},
		{"currency asserted", func(r *TransferRequest) { r.Currency = "USD" }},
		{"metadata value", func(r *TransferRequest) { r.Metadata = map[string]string{"a": "1", "b": "3"} }},
		{"metadata key renamed", func(r *TransferRequest) { r.Metadata = map[string]string{"a": "1", "c": "2"} }},
		{"metadata key added", func(r *TransferRequest) { r.Metadata = map[string]string{"a": "1", "b": "2", "c": "3"} }},
		{"metadata key removed", func(r *TransferRequest) { r.Metadata = map[string]string{"a": "1"} }},
		{"value boundary moved between keys", func(r *TransferRequest) { r.Metadata = map[string]string{"a": "1b", "": "2"} }},
		{"unicode not normalised (NFD vs NFC)", func(r *TransferRequest) { r.Metadata = map[string]string{"a": "é", "b": "2"} }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := baseRequest()
			tt.mutate(&r)
			if got := Fingerprint(r); got == base {
				t.Fatalf("hash did not change for %s", tt.name)
			}
		})
	}
}

func TestFingerprint_NFCAndNFDDiffer(t *testing.T) {
	nfc, nfd := baseRequest(), baseRequest()
	nfc.Metadata = map[string]string{"name": "é"}  // é as one code point
	nfd.Metadata = map[string]string{"name": "é"} // e + combining accent
	if Fingerprint(nfc) == Fingerprint(nfd) {
		t.Fatal("byte-different strings must hash differently; we do not normalise Unicode")
	}
}
