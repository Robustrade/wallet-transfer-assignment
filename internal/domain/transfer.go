package domain

import (
	"fmt"
	"strings"
)

// MaxIdempotencyKeyBytes is the maximum UTF-8 byte length accepted for a key.
const MaxIdempotencyKeyBytes = 255

type TransferStatus string

const (
	TransferStatusPending   TransferStatus = "PENDING"
	TransferStatusProcessed TransferStatus = "PROCESSED"
	TransferStatusFailed    TransferStatus = "FAILED"
)

type TransferRequest struct {
	IdempotencyKey string `json:"idempotencyKey"`
	FromWalletID   string `json:"fromWalletId"`
	ToWalletID     string `json:"toWalletId"`
	Amount         int64  `json:"amount"`
}

type Transfer struct {
	ID             string
	IdempotencyKey string
	FromWalletID   string
	ToWalletID     string
	Amount         int64
	Status         TransferStatus
	FailureReason  string
}

type TransferFailure struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type TransferResult struct {
	TransferID   string           `json:"transferId,omitempty"`
	Status       TransferStatus   `json:"status"`
	FromWalletID string           `json:"fromWalletId,omitempty"`
	ToWalletID   string           `json:"toWalletId,omitempty"`
	Amount       int64            `json:"amount,omitempty"`
	Error        *TransferFailure `json:"error,omitempty"`
}

func (r TransferRequest) ValidateIdempotencyKey() error {
	if strings.TrimSpace(r.IdempotencyKey) == "" ||
		len(r.IdempotencyKey) > MaxIdempotencyKeyBytes ||
		strings.ContainsRune(r.IdempotencyKey, '\x00') {
		return ErrInvalidIdempotencyKey
	}
	return nil
}

func (r TransferRequest) ValidateDetails() error {
	if strings.TrimSpace(r.FromWalletID) == "" || strings.TrimSpace(r.ToWalletID) == "" {
		return ErrInvalidWalletID
	}
	if strings.ContainsRune(r.FromWalletID, '\x00') || strings.ContainsRune(r.ToWalletID, '\x00') {
		return ErrInvalidWalletID
	}
	if r.FromWalletID == r.ToWalletID {
		return ErrSameWallet
	}
	if r.Amount <= 0 {
		return ErrInvalidAmount
	}
	return nil
}

func (r TransferRequest) Validate() error {
	if err := r.ValidateIdempotencyKey(); err != nil {
		return err
	}
	return r.ValidateDetails()
}

func (t Transfer) Validate() error {
	if strings.TrimSpace(t.ID) == "" || strings.TrimSpace(t.IdempotencyKey) == "" {
		return fmt.Errorf("%w: transfer ID and idempotency key are required", ErrInvalidTransfer)
	}
	if strings.TrimSpace(t.FromWalletID) == "" || strings.TrimSpace(t.ToWalletID) == "" {
		return fmt.Errorf("%w: wallet IDs are required", ErrInvalidTransfer)
	}
	if strings.ContainsRune(t.FromWalletID, '\x00') || strings.ContainsRune(t.ToWalletID, '\x00') {
		return fmt.Errorf("%w: wallet IDs cannot contain NUL", ErrInvalidTransfer)
	}
	if t.FromWalletID == t.ToWalletID {
		return fmt.Errorf("%w: %w", ErrInvalidTransfer, ErrSameWallet)
	}
	if t.Amount <= 0 {
		return fmt.Errorf("%w: %w", ErrInvalidTransfer, ErrInvalidAmount)
	}
	switch t.Status {
	case TransferStatusPending, TransferStatusProcessed:
		if t.FailureReason != "" {
			return fmt.Errorf("%w: non-failed transfer cannot have a failure reason", ErrInvalidTransfer)
		}
	case TransferStatusFailed:
		if strings.TrimSpace(t.FailureReason) == "" {
			return fmt.Errorf("%w: failed transfer requires a failure reason", ErrInvalidTransfer)
		}
	default:
		return fmt.Errorf("%w: unknown status %q", ErrInvalidTransfer, t.Status)
	}
	return nil
}

func (t *Transfer) TransitionTo(next TransferStatus, failureReason string) error {
	if t.Status != TransferStatusPending || (next != TransferStatusProcessed && next != TransferStatusFailed) {
		return fmt.Errorf("%w: %s to %s", ErrInvalidStateTransition, t.Status, next)
	}
	if next == TransferStatusFailed && strings.TrimSpace(failureReason) == "" {
		return fmt.Errorf("%w: failed transfer requires a failure reason", ErrInvalidTransfer)
	}
	if next == TransferStatusProcessed && failureReason != "" {
		return fmt.Errorf("%w: processed transfer cannot have a failure reason", ErrInvalidTransfer)
	}

	t.Status = next
	t.FailureReason = failureReason
	return nil
}
