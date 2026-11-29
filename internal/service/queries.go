package service

import (
	"context"
	"fmt"

	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/domain"
)

// GetWallet returns a user wallet's current balance. It is a plain read
// on the primary: it never waits on a transfer's row lock and always sees
// committed transfers (read-your-writes). SYSTEM wallets are internal and
// reported as not found.
func (s *TransferService) GetWallet(ctx context.Context, id domain.WalletID) (*domain.Wallet, error) {
	w, err := s.store.GetWallet(ctx, id)
	if err != nil {
		return nil, err
	}
	if w.IsSystem() {
		return nil, fmt.Errorf("%w: %s", domain.ErrWalletNotFound, id)
	}
	return w, nil
}

// GetTransfer returns a transfer by id, so a client that lost a response
// can check the outcome.
func (s *TransferService) GetTransfer(ctx context.Context, id string) (*domain.Transfer, error) {
	return s.store.GetTransfer(ctx, id)
}
