package service

import (
	"context"
	"errors"
	"strings"

	"github.com/KavyaPeraka/wallet-transfer-assignment/internal/domain"
	"github.com/KavyaPeraka/wallet-transfer-assignment/internal/repository"
)

var ErrInvalidWallet = errors.New("invalid wallet")

type WalletService struct {
	store *repository.Store
}

func NewWalletService(store *repository.Store) *WalletService {
	return &WalletService{store: store}
}

func (s *WalletService) Create(ctx context.Context, wallet domain.Wallet) error {
	wallet.ID = strings.TrimSpace(wallet.ID)
	if wallet.ID == "" || wallet.Balance < 0 {
		return ErrInvalidWallet
	}
	return s.store.CreateWallet(ctx, wallet)
}

func (s *WalletService) Get(ctx context.Context, id string) (domain.Wallet, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return domain.Wallet{}, ErrInvalidWallet
	}
	return s.store.GetWallet(ctx, id)
}
