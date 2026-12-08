package domain

import (
	"fmt"
	"time"
	"unicode/utf8"
)

// MaxWalletIDLength matches wallets.wallet_id VARCHAR(64).
// VARCHAR(n) counts characters, so the limit is measured in Unicode code points, not bytes.
const MaxWalletIDLength = 64

// TransferStatus is the state of a transfer. Allowed moves: PENDING -> PROCESSED, PENDING -> FAILED.
type TransferStatus string

const (
	TransferPending   TransferStatus = "PENDING"
	TransferProcessed TransferStatus = "PROCESSED"
	TransferFailed    TransferStatus = "FAILED"
)

// FailureInsufficientFunds is the failure_reason stored when the balance check fails.
const FailureInsufficientFunds = "INSUFFICIENT_FUNDS"

// Transfer moves Amount from FromWalletID to ToWalletID. ID is zero until persisted.
type Transfer struct {
	ID            int64
	FromWalletID  string
	ToWalletID    string
	Amount        int64
	Status        TransferStatus
	FailureReason string
	CreatedAt     time.Time
}

// NewTransfer validates the request against DESIGN.md §4 and returns a PENDING transfer.
// It returns an error wrapping ErrInvalidInput when a wallet ID is empty or too long,
// the amount is not positive, or source and destination are the same wallet.
func NewTransfer(fromWalletID, toWalletID string, amount int64) (*Transfer, error) {
	switch {
	case fromWalletID == "" || toWalletID == "":
		return nil, fmt.Errorf("%w: fromWalletId and toWalletId are required", ErrInvalidInput)
	case utf8.RuneCountInString(fromWalletID) > MaxWalletIDLength || utf8.RuneCountInString(toWalletID) > MaxWalletIDLength:
		return nil, fmt.Errorf("%w: wallet IDs must be at most %d characters", ErrInvalidInput, MaxWalletIDLength)
	case amount <= 0:
		return nil, fmt.Errorf("%w: amount must be positive", ErrInvalidInput)
	case fromWalletID == toWalletID:
		return nil, fmt.Errorf("%w: fromWalletId and toWalletId must differ", ErrInvalidInput)
	}
	return &Transfer{
		FromWalletID: fromWalletID,
		ToWalletID:   toWalletID,
		Amount:       amount,
		Status:       TransferPending,
	}, nil
}

// MarkProcessed moves PENDING -> PROCESSED. Any other source state returns ErrInvalidTransition.
func (t *Transfer) MarkProcessed() error {
	if t.Status != TransferPending {
		return fmt.Errorf("%w: %s to PROCESSED", ErrInvalidTransition, t.Status)
	}
	t.Status = TransferProcessed
	return nil
}

// MarkFailed moves PENDING -> FAILED and records reason.
// It returns ErrInvalidTransition from any other state, and ErrInvalidInput for an empty reason.
func (t *Transfer) MarkFailed(reason string) error {
	if t.Status != TransferPending {
		return fmt.Errorf("%w: %s to FAILED", ErrInvalidTransition, t.Status)
	}
	if reason == "" {
		return fmt.Errorf("%w: failure reason is required", ErrInvalidInput)
	}
	t.Status = TransferFailed
	t.FailureReason = reason
	return nil
}
