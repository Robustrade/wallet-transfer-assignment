package idempotency

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"wallet/entity"
)

func Signature(r entity.TransferRequestInput) string {
	// All tuple elements are strings or int64, which JSON can always encode.
	data, _ := json.Marshal([3]any{r.FromWalletId, r.ToWalletId, r.Amount})
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
