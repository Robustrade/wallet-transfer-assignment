package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
)

// fingerprintDomain versions the hash. Changing which fields are hashed
// means introducing v2, never silently changing v1.
const fingerprintDomain = "transfer:v1:"

// fingerprintV1 lists exactly the fields that give a request its meaning.
// The idempotency key is excluded: it is the lookup key, not the payload.
type fingerprintV1 struct {
	From     WalletID          `json:"from"`
	To       WalletID          `json:"to"`
	Amount   int64             `json:"amount"`
	Currency Currency          `json:"currency"` // "" when not asserted
	Metadata map[string]string `json:"metadata"` // nil normalised to {}
}

// Fingerprint returns a hex SHA-256 of the request's canonical form.
//
// It is computed from decoded values, so whitespace and JSON key order in
// the original body never change it. encoding/json writes struct fields in
// declaration order and sorts map keys, which makes the encoding canonical
// and keeps field boundaries unambiguous. Metadata is included: reusing a
// key with different metadata is a different request.
func Fingerprint(r TransferRequest) string {
	metadata := r.Metadata
	if metadata == nil {
		metadata = map[string]string{}
	}
	canonical, err := json.Marshal(fingerprintV1{
		From:     r.FromWalletID,
		To:       r.ToWalletID,
		Amount:   r.Amount,
		Currency: r.Currency,
		Metadata: metadata,
	})
	if err != nil {
		// Only strings, an int64 and a string map are encoded; this cannot fail.
		panic("domain: fingerprint encoding failed: " + err.Error())
	}
	sum := sha256.Sum256(append([]byte(fingerprintDomain), canonical...))
	return hex.EncodeToString(sum[:])
}
