package service

import (
	"context"
	"fmt"
	"regexp"

	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/domain"
)

// transferIDPattern is the canonical UUID text form that transfers.id takes.
var transferIDPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// GetWallet returns a user wallet's current balance. It is a plain read
// on the primary: it never waits on a transfer's row lock and always sees
// committed transfers (read-your-writes). SYSTEM wallets are internal and
// reported as not found.
func (s *TransferService) GetWallet(ctx context.Context, id domain.WalletID) (*domain.Wallet, error) {
	// A malformed id cannot name a wallet. Checking first also keeps NUL and
	// invalid UTF-8, which Postgres text rejects with a 500, away from the database.
	if !id.Valid() {
		return nil, fmt.Errorf("%w: malformed id", domain.ErrWalletNotFound)
	}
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
	// Same for transfer ids, which are always canonical UUIDs.
	if !transferIDPattern.MatchString(id) {
		return nil, fmt.Errorf("%w: malformed id", domain.ErrTransferNotFound)
	}
	return s.store.GetTransfer(ctx, id)
}
