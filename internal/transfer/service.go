package transfer

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"time"

	"github.com/RahulN12/wallet-transfer-assignment/internal/domain"
	"github.com/RahulN12/wallet-transfer-assignment/internal/postgres"
)

type Service struct{ Store *postgres.Store }

func (s *Service) Create(ctx context.Context, r domain.Request) (domain.Result, error) {
	if err := r.Validate(); err != nil {
		return domain.Result{}, err
	}
	tx, err := s.Store.Begin(ctx)
	if err != nil {
		return domain.Result{}, fmt.Errorf("begin: %w", err)
	}
	defer func() {
		// Cancellation of the request must not prevent releasing a pooled connection.
		cleanup, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = tx.Rollback(cleanup)
	}()
	claimed, err := tx.Claim(ctx, r)
	if err != nil {
		return domain.Result{}, fmt.Errorf("claim: %w", err)
	}
	if !claimed {
		original, result, err := tx.Existing(ctx, r.Key)
		if err != nil {
			return domain.Result{}, fmt.Errorf("replay: %w", err)
		}
		if original != r {
			return domain.Result{}, domain.ErrConflict
		}
		return result, nil
	}
	id, err := newID()
	if err != nil {
		return domain.Result{}, err
	}
	if err = tx.CreateTransfer(ctx, id, r); err != nil {
		return domain.Result{}, fmt.Errorf("create transfer: %w", err)
	}
	balances, err := tx.LockWallets(ctx, r.From, r.To)
	if err != nil {
		return domain.Result{}, fmt.Errorf("lock wallets: %w", err)
	}
	status, httpStatus := "PROCESSED", 201
	var failure *domain.ErrorInfo
	if len(balances) != 2 {
		failure = &domain.ErrorInfo{Code: "wallet_not_found", Message: "source or destination wallet does not exist"}
		httpStatus = 404
	} else {
		failure = domain.CheckBalances(balances[r.From], balances[r.To], r.Amount)
		if failure != nil {
			httpStatus = 422
		}
	}
	response := domain.Response{TransferID: id, From: r.From, To: r.To, Amount: r.Amount, Status: status}
	if failure != nil {
		status = "FAILED"
		response = domain.Response{TransferID: id, Status: status, Error: failure}
	} else if err = tx.Move(ctx, id, r); err != nil {
		return domain.Result{}, fmt.Errorf("move: %w", err)
	}
	body, err := json.Marshal(response)
	if err != nil {
		return domain.Result{}, err
	}
	result := domain.Result{Status: httpStatus, Body: append(body, '\n')}
	if err = tx.Finalize(ctx, id, r.Key, status, failure, result); err != nil {
		return domain.Result{}, fmt.Errorf("finalize: %w", err)
	}
	if err = tx.Commit(ctx); err != nil {
		return domain.Result{}, fmt.Errorf("commit (outcome may be unknown): %w", err)
	}
	return result, nil
}

func newID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}
