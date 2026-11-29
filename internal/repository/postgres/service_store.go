package postgres

import (
	"context"

	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/service"
)

// ServiceStore exposes a Store through the service.Store port. Adapters
// depend on the ports they implement, never the other way round.
type ServiceStore struct {
	*Store
}

var _ service.Store = ServiceStore{}

// WithinTx runs fn with this transaction as its service.UnitOfWork.
func (s ServiceStore) WithinTx(ctx context.Context, fn func(ctx context.Context, uow service.UnitOfWork) error) error {
	return s.Store.WithinTx(ctx, func(ctx context.Context, tx *Tx) error {
		return fn(ctx, tx)
	})
}
