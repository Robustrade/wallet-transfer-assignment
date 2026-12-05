package internal

import (
	"encoding/hex"
	"fmt"
	"math/rand"
	"strings"

	"wallet/entity"
)

func validID(value string) bool {
	return strings.TrimSpace(value) != "" &&
		len(value) <= maxIDLength &&
		!strings.ContainsRune(value, 0)
}

func validTransferRequest(r entity.TransferRequestInput) bool {
	return validID(r.IdempotencyKey) &&
		validID(r.FromWalletId) &&
		validID(r.ToWalletId) &&
		r.FromWalletId != r.ToWalletId &&
		r.Amount > 0
}

func newTransferId() (string, error) {
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", fmt.Errorf("allocate transfer ID: %w", err)
	}
	return hex.EncodeToString(random[:]), nil
}
