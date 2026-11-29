// Package api defines the JSON shapes of the HTTP contract
// (docs/design/02-design.md §3). The service uses them to build responses
// that are stored for idempotent replay; the handler uses them for
// everything else, so both produce byte-identical documents.
package api

import (
	"net/http"
	"time"

	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/domain"
)

// ProblemContentType is the media type of RFC 9457 error documents.
const ProblemContentType = "application/problem+json"

// Error codes returned in Problem.Code. Validation codes come from the
// domain package (domain.CodeInvalidAmount and friends).
const (
	CodeInsufficientFunds      = "insufficient_funds"
	CodeCurrencyMismatch       = "currency_mismatch"
	CodeIdempotencyKeyReused   = "idempotency_key_reused"
	CodeIdempotencyKeyMismatch = "idempotency_key_mismatch"
	CodeWalletNotFound         = "wallet_not_found"
	CodeTransferNotFound       = "transfer_not_found"
	CodeSystemWalletForbidden  = "system_wallet_forbidden"
	CodeInvalidJSON            = "invalid_json"
	CodeNotFound               = "not_found"
	CodeMethodNotAllowed       = "method_not_allowed"
	CodePayloadTooLarge        = "payload_too_large"
	CodeUnsupportedMediaType   = "unsupported_media_type"
	CodeServiceUnavailable     = "service_unavailable"
	CodeInternalError          = "internal_error"
)

var titles = map[string]string{
	CodeInsufficientFunds:     "Insufficient funds",
	CodeCurrencyMismatch:      "Currency mismatch",
	CodeIdempotencyKeyReused:  "Idempotency key reused with a different request",
	CodeWalletNotFound:        "Wallet not found",
	CodeTransferNotFound:      "Transfer not found",
	CodeSystemWalletForbidden: "System wallets cannot be used",
}

// Problem is an RFC 9457 problem document with a stable code extension.
type Problem struct {
	Type     string    `json:"type"`
	Title    string    `json:"title"`
	Status   int       `json:"status"`
	Code     string    `json:"code"`
	Detail   string    `json:"detail,omitempty"`
	Transfer *Transfer `json:"transfer,omitempty"`
}

// NewProblem builds a problem document for code.
func NewProblem(status int, code, detail string) Problem {
	title, ok := titles[code]
	if !ok {
		title = http.StatusText(status)
	}
	return Problem{
		Type:   "urn:wallet-transfer:problem:" + code,
		Title:  title,
		Status: status,
		Code:   code,
		Detail: detail,
	}
}

// Transfer is the public representation of a transfer.
type Transfer struct {
	ID             string            `json:"id"`
	IdempotencyKey string            `json:"idempotencyKey"`
	FromWalletID   string            `json:"fromWalletId"`
	ToWalletID     string            `json:"toWalletId"`
	Amount         int64             `json:"amount"`
	Currency       string            `json:"currency"`
	Status         string            `json:"status"`
	FailureReason  *string           `json:"failureReason"`
	Metadata       map[string]string `json:"metadata"`
	CreatedAt      time.Time         `json:"createdAt"`
	UpdatedAt      time.Time         `json:"updatedAt"`
}

// FromTransfer converts a domain transfer.
func FromTransfer(t *domain.Transfer) Transfer {
	var reason *string
	if t.FailureReason != "" {
		r := string(t.FailureReason)
		reason = &r
	}
	metadata := t.Metadata
	if metadata == nil {
		metadata = map[string]string{}
	}
	return Transfer{
		ID:             t.ID,
		IdempotencyKey: t.IdempotencyKey,
		FromWalletID:   string(t.FromWalletID),
		ToWalletID:     string(t.ToWalletID),
		Amount:         t.Amount.Int64(),
		Currency:       string(t.Currency),
		Status:         string(t.Status),
		FailureReason:  reason,
		Metadata:       metadata,
		CreatedAt:      t.CreatedAt.UTC(),
		UpdatedAt:      t.UpdatedAt.UTC(),
	}
}

// Wallet is the public representation of a wallet balance.
type Wallet struct {
	ID        string    `json:"id"`
	Currency  string    `json:"currency"`
	Balance   int64     `json:"balance"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// FromWallet converts a domain wallet.
func FromWallet(w *domain.Wallet) Wallet {
	return Wallet{ID: string(w.ID), Currency: string(w.Currency), Balance: w.Balance, UpdatedAt: w.UpdatedAt.UTC()}
}
