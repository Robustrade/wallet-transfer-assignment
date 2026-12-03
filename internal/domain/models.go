package domain

import "errors"

type TransferStatus string

const (
	TransferPending   TransferStatus = "PENDING"
	TransferProcessed TransferStatus = "PROCESSED"
	TransferFailed    TransferStatus = "FAILED"
)

var ErrInvalidTransition = errors.New("invalid transfer state transition")

type Wallet struct {
	ID      string `json:"id"`
	Balance int64  `json:"balance"`
}

type Transfer struct {
	ID             string
	IdempotencyKey string
	FromWalletID   string
	ToWalletID     string
	Amount         int64
	Status         TransferStatus
	FailureCode    string
}

func (t *Transfer) Process() error {
	if t.Status != TransferPending {
		return ErrInvalidTransition
	}
	t.Status = TransferProcessed
	t.FailureCode = ""
	return nil
}

func (t *Transfer) Fail(code string) error {
	if t.Status != TransferPending || code == "" {
		return ErrInvalidTransition
	}
	t.Status = TransferFailed
	t.FailureCode = code
	return nil
}
