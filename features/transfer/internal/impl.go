package internal

import (
	"context"
	"errors"

	"wallet/entity"
	"wallet/entity/deps"
	"wallet/features/idempotency"
	"wallet/features/wallet"
	"wallet/service/db"
)

const maxIDLength = 200

type service struct {
	transferRepo    db.TransferRepository
	walletRepo      db.WalletRepository
	ledgerRepo      db.LedgerRepository
	idempotencyRepo db.IdempotencyRepository
}

func NewService(
	transferRepo db.TransferRepository,
	walletRepo db.WalletRepository,
	ledgerRepo db.LedgerRepository,
	idempotencyRepo db.IdempotencyRepository,
) deps.Transfer {
	return &service{
		transferRepo:    transferRepo,
		walletRepo:      walletRepo,
		ledgerRepo:      ledgerRepo,
		idempotencyRepo: idempotencyRepo,
	}
}

func (s *service) Create(ctx context.Context, r entity.TransferRequestInput) (entity.TransferMeta, error) {
	if !validTransferRequest(r) {
		return entity.TransferMeta{}, entity.ErrInvalidRequest
	}

	transferID, err := newTransferId()
	if err != nil {
		return entity.TransferMeta{}, err
	}

	claim := entity.DBIdempotencyRecord{
		Key:              r.IdempotencyKey,
		TransferId:       transferID,
		RequestSignature: idempotency.Signature(r),
	}

	inserted, err := s.idempotencyRepo.TryClaim(ctx, claim)
	if err != nil {
		return entity.TransferMeta{}, err
	}
	if !inserted {
		return s.replay(ctx, claim)
	}

	tr := entity.DBTransfer{
		Id:           claim.TransferId,
		FromWalletId: r.FromWalletId,
		ToWalletId:   r.ToWalletId,
		Amount:       r.Amount,
		Status:       entity.TransferPending,
	}

	if err := s.process(ctx, &tr); err != nil {
		return entity.TransferMeta{}, err
	}

	return mapToTransferMeta(tr, false), nil
}

func (s *service) replay(ctx context.Context, claim entity.DBIdempotencyRecord) (entity.TransferMeta, error) {
	original, err := s.idempotencyRepo.FindByKey(ctx, claim.Key)
	if err != nil {
		return entity.TransferMeta{}, err
	}
	if original.RequestSignature != claim.RequestSignature {
		return entity.TransferMeta{}, entity.ErrKeyConflict
	}

	tr, err := s.transferRepo.FindByID(ctx, original.TransferId)
	if err != nil {
		return entity.TransferMeta{}, err
	}

	return mapToTransferMeta(tr, true), nil
}

func (s *service) process(ctx context.Context, tr *entity.DBTransfer) error {
	err := s.walletRepo.LockWallets(ctx, tr.FromWalletId, tr.ToWalletId)
	if err != nil {
		if errors.Is(err, db.ErrWalletNotFound) {
			return entity.ErrWalletMissing
		}
		return err
	}

	fromBal, err := s.walletRepo.GetBalance(ctx, tr.FromWalletId)
	if err != nil {
		return err
	}

	toBal, err := s.walletRepo.GetBalance(ctx, tr.ToWalletId)
	if err != nil {
		return err
	}

	nextFromBal, nextToBal, enoughFunds, err := wallet.ClosingBalances(fromBal, toBal, tr.Amount)
	if err != nil {
		return err
	}

	err = s.transferRepo.CreatePending(ctx, *tr)
	if err != nil {
		return err
	}

	if !enoughFunds {
		reason := entity.InsufficientFunds
		if err := s.transferRepo.MarkFailed(ctx, tr.Id, reason); err != nil {
			return err
		}
		tr.Status = entity.TransferFailed
		tr.FailureCode = &reason
		return nil
	}

	return s.completeTransfer(ctx, tr, nextFromBal, nextToBal)
}

func (s *service) completeTransfer(ctx context.Context, tr *entity.DBTransfer, fromBal, toBal int64) error {
	err := s.walletRepo.SetBalance(ctx, tr.FromWalletId, fromBal)
	if err != nil {
		return err
	}

	err = s.walletRepo.SetBalance(ctx, tr.ToWalletId, toBal)
	if err != nil {
		return err
	}

	err = s.ledgerRepo.RecordTransfer(ctx, *tr, fromBal, toBal)
	if err != nil {
		return err
	}

	err = s.transferRepo.MarkProcessed(ctx, tr.Id)
	if err != nil {
		return err
	}

	tr.Status = entity.TransferProcessed
	return nil
}
