// Package service orchestrates transfers: idempotency, locking, the domain
// posting rule and persistence, all inside one database transaction.
package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/api"
	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/domain"
)

// Result is the HTTP outcome of a transfer request. Status and Body are
// exactly what is stored for idempotent replay.
type Result struct {
	Status   int
	Body     []byte // JSON: an api.Transfer or an api.Problem
	Replayed bool   // true when served from a stored idempotency record
}

// TransferService executes wallet transfers.
type TransferService struct {
	store Store
	hooks Hooks
}

// Hooks let tests pause or fail a transfer at a precise point inside its
// transaction, to widen race windows and inject faults. Production code
// leaves them nil.
type Hooks struct {
	// AfterInsertTransfer runs once both wallets are locked and the PENDING
	// transfer row exists, so the wallet row locks and the FK KEY SHARE
	// locks are all held. A non-nil error aborts the attempt like any other
	// error from inside the transaction (and may be retried).
	AfterInsertTransfer func(ctx context.Context) error
}

// Option configures a TransferService.
type Option func(*TransferService)

// WithHooks installs test hooks.
func WithHooks(h Hooks) Option {
	return func(s *TransferService) { s.hooks = h }
}

// NewTransferService returns a service backed by store.
func NewTransferService(store Store, opts ...Option) *TransferService {
	s := &TransferService{store: store}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// CreateTransfer validates req and executes it in one transaction.
//
// Business outcomes (201 PROCESSED, 422 insufficient_funds, 422
// currency_mismatch) are returned as a Result and stored against the
// idempotency key in the same transaction. Everything else (validation,
// unknown or SYSTEM wallets, a reused key, infrastructure failures) is
// returned as an error, rolls back, and stores nothing.
func (s *TransferService) CreateTransfer(ctx context.Context, req domain.TransferRequest) (Result, error) {
	return s.run(ctx, req, false)
}

func (s *TransferService) run(ctx context.Context, req domain.TransferRequest, allowSystem bool) (Result, error) {
	if err := req.Validate(); err != nil {
		return Result{}, err
	}
	hash := domain.Fingerprint(req)

	var res Result
	err := s.store.WithinTx(ctx, func(ctx context.Context, uow UnitOfWork) error {
		var err error
		res, err = s.execute(ctx, uow, req, hash, allowSystem)
		return err
	})
	if err != nil {
		return Result{}, err
	}
	return res, nil
}

// execute is the body of the transfer transaction. The order of steps is
// the design's (02-design §2.2): claim the key, lock both wallets, and
// only then insert rows that reference them. SYSTEM wallets are allowed
// only on the internal funding path.
func (s *TransferService) execute(ctx context.Context, uow UnitOfWork, req domain.TransferRequest, hash string, allowSystem bool) (Result, error) {
	claimed, err := uow.ClaimIdempotencyKey(ctx, req.IdempotencyKey, hash)
	if err != nil {
		return Result{}, err
	}
	if !claimed {
		if !allowSystem {
			// A public request can match a stored funding fingerprint by
			// copying it exactly. It must still be refused, not replayed.
			if err := forbidSystemWallets(ctx, uow, req.FromWalletID, req.ToWalletID); err != nil {
				return Result{}, err
			}
		}
		return replay(ctx, uow, req.IdempotencyKey, hash)
	}

	from, to, err := uow.LockWalletsForTransfer(ctx, req.FromWalletID, req.ToWalletID)
	if err != nil {
		return Result{}, err
	}
	if !allowSystem && (from.IsSystem() || to.IsSystem()) {
		return Result{}, domain.ErrSystemWalletForbidden
	}
	if err := domain.CheckParties(from, to, req.Currency); err != nil {
		if !errors.Is(err, domain.ErrCurrencyMismatch) {
			return Result{}, err
		}
		res, err := problemResult(http.StatusUnprocessableEntity, api.CodeCurrencyMismatch,
			fmt.Sprintf("%s holds %s and %s holds %s", from.ID, from.Currency, to.ID, to.Currency), nil)
		if err != nil {
			return Result{}, err
		}
		return res, uow.CompleteIdempotencyRecord(ctx, req.IdempotencyKey, res.Status, res.Body, "")
	}

	amount, err := domain.NewAmount(req.Amount)
	if err != nil {
		return Result{}, err
	}
	tr := domain.NewPendingTransfer(req.IdempotencyKey, from.ID, to.ID, amount, from.Currency, req.Metadata)
	if err := uow.InsertTransfer(ctx, tr); err != nil {
		return Result{}, err
	}
	if s.hooks.AfterInsertTransfer != nil {
		if err := s.hooks.AfterInsertTransfer(ctx); err != nil {
			return Result{}, err
		}
	}

	var res Result
	entries, err := domain.Post(tr, from, to)
	switch {
	case err == nil:
		if err := uow.ApplyBalanceChanges(ctx,
			domain.BalanceChange{Wallet: from, Delta: -amount.Int64()},
			domain.BalanceChange{Wallet: to, Delta: amount.Int64()}); err != nil {
			return Result{}, err
		}
		if err := uow.InsertLedgerEntries(ctx, entries); err != nil {
			return Result{}, err
		}
		if err := uow.FinishTransfer(ctx, tr); err != nil {
			return Result{}, err
		}
		if res, err = jsonResult(http.StatusCreated, api.FromTransfer(tr)); err != nil {
			return Result{}, err
		}

	case errors.Is(err, domain.ErrInsufficientFunds):
		if err := uow.FinishTransfer(ctx, tr); err != nil {
			return Result{}, err
		}
		view := api.FromTransfer(tr)
		res, err = problemResult(http.StatusUnprocessableEntity, api.CodeInsufficientFunds,
			fmt.Sprintf("%s cannot cover %d %s", from.ID, amount, tr.Currency), &view)
		if err != nil {
			return Result{}, err
		}

	default:
		return Result{}, err
	}
	return res, uow.CompleteIdempotencyRecord(ctx, req.IdempotencyKey, res.Status, res.Body, tr.ID)
}

// replay returns the stored outcome for a key another request already
// completed. The claim waited for that request's transaction, so under
// READ COMMITTED the stored response is visible here. A different
// fingerprint means a different request under the same key: it is
// rejected and the original outcome stays as it is.
func replay(ctx context.Context, uow UnitOfWork, key, hash string) (Result, error) {
	rec, err := uow.GetIdempotencyRecord(ctx, key)
	if err != nil {
		return Result{}, err
	}
	if rec.RequestHash != hash {
		return Result{}, domain.ErrIdempotencyKeyReused
	}
	return Result{Status: rec.ResponseStatus, Body: rec.ResponseBody, Replayed: true}, nil
}

func jsonResult(status int, v any) (Result, error) {
	body, err := json.Marshal(v)
	if err != nil {
		return Result{}, fmt.Errorf("encode response: %w", err)
	}
	return Result{Status: status, Body: body}, nil
}

func problemResult(status int, code, detail string, transfer *api.Transfer) (Result, error) {
	p := api.NewProblem(status, code, detail)
	p.Transfer = transfer
	return jsonResult(status, p)
}

// forbidSystemWallets returns ErrSystemWalletForbidden if either wallet is
// a SYSTEM wallet. It reads on the transaction's own connection without a
// lock: a wallet's kind never changes (a database trigger guards it). It
// runs only on replays; a new transfer checks the locked rows instead.
func forbidSystemWallets(ctx context.Context, uow UnitOfWork, ids ...domain.WalletID) error {
	for _, id := range ids {
		w, err := uow.GetWallet(ctx, id)
		if errors.Is(err, domain.ErrWalletNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		if w.IsSystem() {
			return domain.ErrSystemWalletForbidden
		}
	}
	return nil
}
