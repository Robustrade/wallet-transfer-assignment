package service_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/vidyadharbusam/wallet-transfer-assignment/internal/domain"
	"github.com/vidyadharbusam/wallet-transfer-assignment/internal/service"
)

func TestTransferRejectsOversizedIdentifiersBeforeDatabase(t *testing.T) {
	transfers := service.NewTransferService(nil)
	tests := []service.TransferRequest{
		{
			IdempotencyKey: strings.Repeat("k", service.MaxIdempotencyKeyBytes+1),
			FromWalletID:   "source",
			ToWalletID:     "destination",
			Amount:         1,
		},
		{
			IdempotencyKey: "key",
			FromWalletID:   strings.Repeat("w", service.MaxWalletIDBytes+1),
			ToWalletID:     "destination",
			Amount:         1,
		},
	}
	for _, request := range tests {
		if _, err := transfers.CreateTransfer(context.Background(), request); !errors.Is(
			err,
			service.ErrInvalidRequest,
		) {
			t.Fatalf("error = %v, want invalid request", err)
		}
	}
}

func TestWalletRejectsOversizedIdentifierBeforeDatabase(t *testing.T) {
	wallets := service.NewWalletService(nil)
	_, err := wallets.Create(context.Background(), domain.Wallet{
		ID: strings.Repeat("w", service.MaxWalletIDBytes+1),
	})
	if !errors.Is(err, service.ErrInvalidWallet) {
		t.Fatalf("error = %v, want invalid wallet", err)
	}
}
