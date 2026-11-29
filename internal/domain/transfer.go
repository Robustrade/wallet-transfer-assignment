package domain

import (
	"errors"
	"fmt"
	"time"
)

// TransferStatus is the lifecycle state of a transfer.
type TransferStatus string

const (
	StatusPending   TransferStatus = "PENDING"
	StatusProcessed TransferStatus = "PROCESSED"
	StatusFailed    TransferStatus = "FAILED"
)

// FailureReason explains why a transfer ended FAILED.
type FailureReason string

const FailureInsufficientFunds FailureReason = "insufficient_funds"

var ErrInvalidTransition = errors.New("invalid transfer status transition")

// Transfer moves Amount from FromWalletID to ToWalletID.
//
// The only legal transitions are PENDING -> PROCESSED and
// PENDING -> FAILED. The database enforces the same rule with a trigger,
// so a bug in either layer cannot move a finished transfer again.
type Transfer struct {
	ID             string
	IdempotencyKey string
	FromWalletID   WalletID
	ToWalletID     WalletID
	Amount         Amount
	Currency       Currency
	Status         TransferStatus
	FailureReason  FailureReason // set only when Status is FAILED
	Metadata       map[string]string
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// NewPendingTransfer returns a transfer in its initial state.
func NewPendingTransfer(key string, from, to WalletID, amount Amount, currency Currency, metadata map[string]string) *Transfer {
	if metadata == nil {
		metadata = map[string]string{}
	}
	return &Transfer{
		IdempotencyKey: key,
		FromWalletID:   from,
		ToWalletID:     to,
		Amount:         amount,
		Currency:       currency,
		Status:         StatusPending,
		Metadata:       metadata,
	}
}

// MarkProcessed records that both ledger legs were posted.
func (t *Transfer) MarkProcessed() error {
	if t.Status != StatusPending {
		return fmt.Errorf("%w: %s -> %s", ErrInvalidTransition, t.Status, StatusProcessed)
	}
	t.Status = StatusProcessed
	return nil
}

// MarkFailed records a business failure such as insufficient funds.
func (t *Transfer) MarkFailed(reason FailureReason) error {
	if t.Status != StatusPending {
		return fmt.Errorf("%w: %s -> %s", ErrInvalidTransition, t.Status, StatusFailed)
	}
	if reason == "" {
		return errors.New("failure reason is required")
	}
	t.Status = StatusFailed
	t.FailureReason = reason
	return nil
}
