package domain

// Amount is expressed in the smallest currency unit (for INR, paise).
// Using int64 avoids floating-point rounding errors in financial calculations.
type CreateTransferRequest struct {
	IdempotencyKey string `json:"idempotencyKey" binding:"required"`
	FromWalletID   string `json:"fromWalletId" binding:"required"`
	ToWalletID     string `json:"toWalletId" binding:"required"`
	Amount         int64  `json:"amount" binding:"required,gt=0"`
}

type TransferResponse struct {
	TransferID   int64  `json:"transferId,omitempty"`
	Status       string `json:"status"`
	FromWalletID string `json:"fromWalletId"`
	ToWalletID   string `json:"toWalletId"`
	Amount       int64  `json:"amount"`
	Message      string `json:"message"`
}

type APIError struct {
	Error string `json:"error"`
}
