package transaction_runner

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"wallet/entity"

	"wallet/entity/deps"
	"wallet/features/transfer"
	"wallet/service/db"
)

// CreateDeps wires the transfer feature to the caller's open transaction.
// The caller owns commit and rollback.
func CreateDeps(tx *sql.Tx) deps.Transfer {
	return transfer.Impl(transfer.Config{
		TransferRepo:    db.New(tx),
		WalletRepo:      db.NewWalletRepository(tx),
		LedgerRepo:      db.NewLedgerRepository(tx),
		IdempotencyRepo: db.NewIdempotencyRepository(tx),
	})
}

type Service struct {
	database *sql.DB
}

func New(database *sql.DB) *Service {
	return &Service{database: database}
}

func (s *Service) Create(ctx context.Context, request entity.TransferRequestInput) (entity.TransferMeta, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	tx, err := s.database.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return entity.TransferMeta{}, fmt.Errorf("begin transfer: %w: %w", entity.ErrUnavailable, err)
	}
	defer tx.Rollback()

	result, err := CreateDeps(tx).Create(ctx, request)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return entity.TransferMeta{}, fmt.Errorf(
				"execute transfer: %w: %w",
				entity.ErrUnavailable,
				err,
			)
		}

		return entity.TransferMeta{}, err
	}

	if err := tx.Commit(); err != nil {
		return entity.TransferMeta{}, fmt.Errorf(
			"confirm transfer commit: %w: %w", entity.ErrUnavailable, err,
		)
	}

	return result, nil
}
