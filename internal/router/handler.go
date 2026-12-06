package router

import (
	"context"
	"errors"
	"net/http"
	"wallet-transfer-app/version1/internal/models"
	"wallet-transfer-app/version1/internal/wallet/transaction"

	"github.com/gin-gonic/gin"
)

type TransferService interface {
	InitiateTransfer(ctx context.Context, req *models.TransferRequest) (*models.TransferResponse, error)
}

type transferHandler struct {
	service TransferService
}

// POST /transfers
func (tr *transferHandler) makeTransfer(ctx *gin.Context) {
	var req models.TransferRequest
	if err := ctx.ShouldBindJSON(&req); err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	resp, err := tr.service.InitiateTransfer(ctx.Request.Context(), &req)
	switch {
	case errors.Is(err, transaction.ErrMissingIdempotencyKey),
		errors.Is(err, transaction.ErrIdempotencyKeyTooLong),
		errors.Is(err, transaction.ErrInvalidIdempotencyKey),
		errors.Is(err, transaction.ErrInvalidAmount),
		errors.Is(err, transaction.ErrAmountTooLarge),
		errors.Is(err, transaction.ErrSameAccount),
		errors.Is(err, transaction.ErrCurrencyMismatch):
		ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	case errors.Is(err, transaction.ErrAccountNotFound):
		ctx.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	case errors.Is(err, transaction.ErrAccountNotActive),
		errors.Is(err, transaction.ErrInsufficientFunds),
		errors.Is(err, transaction.ErrBalanceLimitExceeded),
		errors.Is(err, transaction.ErrIdempotencyKeyReused),
		errors.Is(err, transaction.ErrTransferFailed):
		ctx.JSON(http.StatusUnprocessableEntity, gin.H{"error": err.Error()})
		return
	case errors.Is(err, transaction.ErrTransferBusy):
		ctx.Header("Retry-After", retryAfterSeconds)
		ctx.JSON(http.StatusServiceUnavailable, gin.H{"error": err.Error()})
		return
	}
	if err != nil {
		ctx.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
		return
	}

	ctx.JSON(http.StatusCreated, resp)
}
