package service

import (
	"context"

	"github.com/Robustrade/wallet-transfer-assignment/internal/domain"
)

// The interfaces below are declared here, next to their consumer, so the service
// never imports the postgres package. internal/repository/postgres implements them.

// WalletRepository reads and updates wallet balances.
type WalletRepository interface {
	// LockByIDs selects the wallets FOR UPDATE, ORDER BY wallet_id ASC (DESIGN.md §6 step 3).
	// Missing IDs are absent from the result. The caller decides on 404.
	LockByIDs(ctx context.Context, ids []string) ([]domain.Wallet, error)

	// SetBalance overwrites the stored balance of one wallet.
	SetBalance(ctx context.Context, walletID string, balance int64) error
}

// TransferRepository persists transfers.
type TransferRepository interface {
	// Create inserts the transfer and sets t.ID from the generated identity.
	Create(ctx context.Context, t *domain.Transfer) error
}

// LedgerRepository persists double-entry rows.
type LedgerRepository interface {
	// CreateEntries inserts the entries for one transfer (exactly two per DESIGN.md §5).
	CreateEntries(ctx context.Context, entries []domain.LedgerEntry) error
}

// IdempotencyRepository stores the outcome of each idempotency key.
type IdempotencyRepository interface {
	// Claim inserts the key with its request hash and no response.
	// It returns domain.ErrIdempotencyKeyExists on a unique violation.
	Claim(ctx context.Context, key, requestHash string) error

	// Find returns the record for key, or domain.ErrNotFound.
	Find(ctx context.Context, key string) (*domain.IdempotencyRecord, error)

	// Complete stores the transfer link and the response to replay.
	Complete(ctx context.Context, key string, transferID int64, status int, body []byte) error
}

// Repositories groups the repositories that run inside one transaction.
type Repositories struct {
	Wallets     WalletRepository
	Transfers   TransferRepository
	Ledger      LedgerRepository
	Idempotency IdempotencyRepository
}

// UnitOfWork runs fn inside one database transaction. A non-nil error from fn rolls
// back every write made through the Repositories it was given.
type UnitOfWork interface {
	Within(ctx context.Context, fn func(Repositories) error) error
}
