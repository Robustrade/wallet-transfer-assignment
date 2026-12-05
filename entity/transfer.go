package entity

import (
	"time"
)

type DBTransferStatus string

const (
	TransferPending   DBTransferStatus = "PENDING"
	TransferProcessed DBTransferStatus = "PROCESSED"
	TransferFailed    DBTransferStatus = "FAILED"
)

type DBTransfer struct {
	Id           string
	FromWalletId string
	ToWalletId   string
	Amount       int64
	Status       DBTransferStatus
	FailureCode  *string
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// TransferRequest is the transport-independent create command. Amount is INR paise.
type TransferRequestInput struct {
	IdempotencyKey, FromWalletId, ToWalletId string
	Amount                                   int64
}

// TransferMeta is the committed feature result. Replayed is for observability.
type TransferMeta struct {
	TransferId, FromWalletId, ToWalletId string
	Amount                               int64
	Status                               DBTransferStatus
	FailureCode                          string
	Replayed                             bool
}
