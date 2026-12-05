package transfer

import (
	"wallet/entity/deps"
	"wallet/features/transfer/internal"
	"wallet/service/db"
)

type Config struct {
	TransferRepo    db.TransferRepository
	WalletRepo      db.WalletRepository
	LedgerRepo      db.LedgerRepository
	IdempotencyRepo db.IdempotencyRepository
}

func Impl(cfg Config) deps.Transfer {
	return internal.NewService(
		cfg.TransferRepo,
		cfg.WalletRepo,
		cfg.LedgerRepo,
		cfg.IdempotencyRepo,
	)
}
