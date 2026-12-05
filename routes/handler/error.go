package handler

import (
	"errors"
	"net/http"

	"wallet/entity"
)

type ErrorResponse struct {
	Code string `json:"code"`
}

func MapToHttpError(err error) (int, string) {
	switch {
	case errors.Is(err, entity.ErrInvalidRequest):
		return http.StatusBadRequest, "INVALID_REQUEST"
	case errors.Is(err, entity.ErrWalletMissing):
		return http.StatusNotFound, "WALLET_NOT_FOUND"
	case errors.Is(err, entity.ErrKeyConflict):
		return http.StatusConflict, "IDEMPOTENCY_CONFLICT"
	case errors.Is(err, entity.ErrBalanceOverflow):
		return http.StatusUnprocessableEntity, "BALANCE_LIMIT"
	case errors.Is(err, entity.ErrUnavailable):
		return http.StatusServiceUnavailable, "RETRY_SAME_KEY"
	default:
		return http.StatusInternalServerError, "INTERNAL_ERROR"
	}
}
