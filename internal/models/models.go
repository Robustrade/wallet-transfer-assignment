package models

import "github.com/google/uuid"

// TransferRequest is the body of POST /transfers. The binding tags make the
// handler reject missing fields and a zero amount with 400; a negative amount
// or an account id that is not a UUID fails to decode and is rejected the same way.
type TransferRequest struct {
	IdempotencyKey       string    `json:"idempotency_key" binding:"required"`
	SourceAccountID      uuid.UUID `json:"source_account_id" binding:"required"`
	DestinationAccountID uuid.UUID `json:"destination_account_id" binding:"required"`
	Amount               uint64    `json:"amount" binding:"required"`
}

type TransferResponse struct {
	IdempotencyKey       string    `json:"idempotency_key"`
	SourceAccountID      uuid.UUID `json:"source_account_id"`
	DestinationAccountID uuid.UUID `json:"destination_account_id"`
	Amount               uint64    `json:"amount"`
	Status               string    `json:"status"`
}
