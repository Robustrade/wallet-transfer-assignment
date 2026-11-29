// Package service orchestrates transfers: idempotency, locking, the domain
// posting rule and persistence, all inside one database transaction.
package service

import (
	"context"
	"errors"

	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/domain"
)

// Result is the HTTP outcome of a transfer request. Status and Body are
// exactly what is stored for idempotent replay.
type Result struct {
	Status   int
	Body     []byte // JSON: an api.Transfer or an api.Problem
	Replayed bool   // true when served from a stored idempotency record
}

// TransferService executes wallet transfers.
type TransferService struct {
	store Store
}

// NewTransferService returns a service backed by store.
func NewTransferService(store Store) *TransferService {
	return &TransferService{store: store}
}

var errNotImplemented = errors.New("not implemented")

// CreateTransfer executes req.
func (s *TransferService) CreateTransfer(ctx context.Context, req domain.TransferRequest) (Result, error) {
	return Result{}, errNotImplemented
}
