package domain

import (
	"errors"
	"math"
	"strings"
)

const MaxIdentifierBytes = 128

var ErrConflict = errors.New("idempotency key already used for different transfer fields")

type Request struct {
	Key    string `json:"idempotencyKey"`
	From   string `json:"fromWalletId"`
	To     string `json:"toWalletId"`
	Amount int64  `json:"amount"`
}

func (r Request) Validate() error {
	for _, v := range []string{r.Key, r.From, r.To} {
		if v == "" || strings.TrimSpace(v) != v || len(v) > MaxIdentifierBytes || strings.ContainsRune(v, 0) {
			return errors.New("identifiers must contain 1–128 bytes without surrounding whitespace or NUL")
		}
	}
	if r.From == r.To {
		return errors.New("source and destination must differ")
	}
	if r.Amount <= 0 {
		return errors.New("amount must be a positive int64 in minor units")
	}
	return nil
}

type ErrorInfo struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type Response struct {
	TransferID string     `json:"transferId,omitempty"`
	From       string     `json:"fromWalletId,omitempty"`
	To         string     `json:"toWalletId,omitempty"`
	Amount     int64      `json:"amount,omitempty"`
	Status     string     `json:"status,omitempty"`
	Error      *ErrorInfo `json:"error,omitempty"`
}

// Result contains the exact application response persisted before commit.
type Result struct {
	Status int
	Body   []byte
}

// CheckBalances is called only for a validated request and locked wallets.
func CheckBalances(source, destination, amount int64) *ErrorInfo {
	if source < amount {
		return &ErrorInfo{Code: "insufficient_funds", Message: "source wallet has insufficient funds"}
	}
	if destination > math.MaxInt64-amount {
		return &ErrorInfo{Code: "balance_overflow", Message: "destination balance would overflow"}
	}
	return nil
}
