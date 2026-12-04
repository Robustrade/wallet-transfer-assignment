package service

import (
	"context"
	"errors"
	"strings"

	"github.com/vidyadharbusam/wallet-transfer-assignment/internal/domain"
	"github.com/vidyadharbusam/wallet-transfer-assignment/internal/repository"
)

var ErrInvalidWallet = errors.New("invalid wallet")

type WalletService struct {
	store *repository.Store
}

func NewWalletService(store *repository.Store) *WalletService {
	return &WalletService{store: store}
}

func (s *WalletService) Create(ctx context.Context, wallet domain.Wallet) (domain.Wallet, error) {
	wallet.ID = strings.TrimSpace(wallet.ID)
	if !validWalletID(wallet.ID) || wallet.Balance < 0 {
		return domain.Wallet{}, ErrInvalidWallet
	}
	if err := s.store.CreateWallet(ctx, wallet); err != nil {
		return domain.Wallet{}, err
	}
	return wallet, nil
}

func (s *WalletService) Get(ctx context.Context, id string) (domain.Wallet, error) {
	id = strings.TrimSpace(id)
	if !validWalletID(id) {
		return domain.Wallet{}, ErrInvalidWallet
	}
	return s.store.GetWallet(ctx, id)
}
