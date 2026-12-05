package deps

import (
	"context"

	"wallet/entity"
)

type Transfer interface {
	Create(context.Context, entity.TransferRequestInput) (entity.TransferMeta, error)
}

type TransactionRunner interface {
	Create(context.Context, entity.TransferRequestInput) (entity.TransferMeta, error)
}
