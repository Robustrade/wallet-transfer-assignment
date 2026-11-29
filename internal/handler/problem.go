package handler

import (
	"context"
	"errors"
	"net/http"

	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/api"
	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/domain"
)

// errorProblem maps an error to its RFC 9457 problem. Unknown errors become
// a generic 500 so internal details never reach the client.
func errorProblem(err error) api.Problem {
	var re *requestError
	var ve *domain.ValidationError
	switch {
	case errors.As(err, &re):
		return api.NewProblem(re.status, re.code, re.detail)
	case errors.As(err, &ve):
		return api.NewProblem(http.StatusBadRequest, ve.Code, ve.Message)
	case errors.Is(err, domain.ErrWalletNotFound):
		return api.NewProblem(http.StatusNotFound, api.CodeWalletNotFound, err.Error())
	case errors.Is(err, domain.ErrTransferNotFound):
		return api.NewProblem(http.StatusNotFound, api.CodeTransferNotFound, err.Error())
	case errors.Is(err, domain.ErrSystemWalletForbidden):
		return api.NewProblem(http.StatusForbidden, api.CodeSystemWalletForbidden, err.Error())
	case errors.Is(err, domain.ErrIdempotencyKeyReused):
		return api.NewProblem(http.StatusUnprocessableEntity, api.CodeIdempotencyKeyReused,
			"this idempotency key was already used for a different request; use a new key")
	case errors.Is(err, domain.ErrOverflow):
		return api.NewProblem(http.StatusUnprocessableEntity, domain.CodeInvalidAmount,
			"the amount would overflow the destination balance")
	case errors.Is(err, domain.ErrUnavailable), errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return api.NewProblem(http.StatusServiceUnavailable, api.CodeServiceUnavailable,
			"the outcome is unconfirmed; retry with the same idempotency key, which returns the original result if the transfer went through")
	default:
		return api.NewProblem(http.StatusInternalServerError, api.CodeInternalError, "")
	}
}
