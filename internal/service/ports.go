package service

import (
	"context"

	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/domain"
)

// Store is what the service needs from persistence. The postgres package
// provides it (postgres.ServiceStore); the service never imports a driver.
type Store interface {
	// WithinTx runs fn in one transaction, commits if it returns nil and
	// may run it again on a transient conflict, so fn must rebuild all of
	// its state on each call.
	WithinTx(ctx context.Context, fn func(ctx context.Context, uow UnitOfWork) error) error
	GetWallet(ctx context.Context, id domain.WalletID) (*domain.Wallet, error)
	GetSystemWallet(ctx context.Context, currency domain.Currency) (*domain.Wallet, error)
	GetTransfer(ctx context.Context, id string) (*domain.Transfer, error)
}

// UnitOfWork is the set of operations available inside one transaction.
type UnitOfWork interface {
	ClaimIdempotencyKey(ctx context.Context, key, requestHash string) (bool, error)
	GetIdempotencyRecord(ctx context.Context, key string) (*domain.IdempotencyRecord, error)
	CompleteIdempotencyRecord(ctx context.Context, key string, status int, body []byte, transferID string) error

	CreateWallet(ctx context.Context, id domain.WalletID, kind domain.WalletKind, currency domain.Currency) (*domain.Wallet, error)
	GetWallet(ctx context.Context, id domain.WalletID) (*domain.Wallet, error) // plain read, no lock
	LockWalletsForTransfer(ctx context.Context, from, to domain.WalletID) (*domain.Wallet, *domain.Wallet, error)
	ApplyBalanceChanges(ctx context.Context, changes ...domain.BalanceChange) error

	InsertTransfer(ctx context.Context, t *domain.Transfer) error
	FinishTransfer(ctx context.Context, t *domain.Transfer) error
	InsertLedgerEntries(ctx context.Context, entries []domain.LedgerEntry) error
}
