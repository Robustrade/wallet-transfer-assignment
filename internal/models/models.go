package models

import (
	"time"

	"github.com/google/uuid"
)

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

type Idempotency struct {
	IdempotencyKey       string    `json:"idempotency_key"`
	SourceAccountID      uuid.UUID `json:"source_account_id"`
	DestinationAccountID uuid.UUID `json:"destination_account_id"`
	Amount               uint64    `json:"amount"`
	CustomerID           uuid.UUID `json:"customer_id"`
	RequestHash          string    `json:"request_hash"`
	ResponseBody         string    `json:"response_body"`
	CreatedAt            time.Time `json:"created_at"`
}

type WalletCustomer struct {
	CustomerID uuid.UUID `json:"customer_id"`
	Name       string    `json:"name"`
	Email      string    `json:"email"`
	Phone      string    `json:"phone"`
	CreatedAt  time.Time `json:"created_at"`
}

// transaction succesful model

// transaction error models
