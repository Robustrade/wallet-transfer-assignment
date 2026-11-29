package service

import (
	"context"
	"fmt"

	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/domain"
)

// Fund credits wallet to with amount, debited from the SYSTEM wallet of the
// same currency. This is the only way money enters the ledger, so the
// ledger keeps summing to zero.
//
// Fund is internal: cmd/seed and tests call it, the HTTP API never does.
// It runs through the same transaction as CreateTransfer, including the
// idempotency key, so re-running a seed replays instead of minting twice.
func (s *TransferService) Fund(ctx context.Context, key string, to domain.WalletID, amount int64) (Result, error) {
	wallet, err := s.store.GetWallet(ctx, to)
	if err != nil {
		return Result{}, err
	}
	system, err := s.store.GetSystemWallet(ctx, wallet.Currency)
	if err != nil {
		return Result{}, err
	}
	return s.run(ctx, domain.TransferRequest{
		IdempotencyKey: key,
		FromWalletID:   system.ID,
		ToWalletID:     to,
		Amount:         amount,
		Metadata:       map[string]string{"purpose": "funding"},
	}, true)
}

// CreateWallet creates an empty wallet. Internal, like Fund.
func (s *TransferService) CreateWallet(ctx context.Context, id domain.WalletID, kind domain.WalletKind, currency domain.Currency) (*domain.Wallet, error) {
	if !id.Valid() || !currency.Valid() || (kind != domain.WalletKindUser && kind != domain.WalletKindSystem) {
		return nil, fmt.Errorf("create wallet: invalid id %q, kind %q or currency %q", id, kind, currency)
	}
	var w *domain.Wallet
	err := s.store.WithinTx(ctx, func(ctx context.Context, uow UnitOfWork) error {
		var err error
		w, err = uow.CreateWallet(ctx, id, kind, currency)
		return err
	})
	return w, err
}
