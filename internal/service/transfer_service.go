package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/Robustrade/wallet-transfer-assignment/internal/domain"
)

// Status codes for the two stored outcomes. Plain numbers keep net/http out of the service.
const (
	statusProcessed = 201 // transfer PROCESSED
	statusFailed    = 402 // transfer FAILED: insufficient funds
)

// CreateTransferCommand is the input for POST /transfers, after transport decoding.
type CreateTransferCommand struct {
	IdempotencyKey string
	FromWalletID   string
	ToWalletID     string
	Amount         int64
}

// Result is the HTTP-ready outcome (201 PROCESSED or 402 FAILED). Body is the stored JSON,
// so a replay returns the same content.
type Result struct {
	StatusCode int
	Body       []byte
}

// TransferService implements the transfer workflow (DESIGN.md §6 and §7).
type TransferService struct {
	uow UnitOfWork
}

// NewTransferService wires the service to a unit of work.
func NewTransferService(uow UnitOfWork) *TransferService {
	return &TransferService{uow: uow}
}

// transferResponse is the stored JSON body for both the 201 and the 402 outcomes.
type transferResponse struct {
	TransferID    int64                 `json:"transferId"`
	Status        domain.TransferStatus `json:"status"`
	FromWalletID  string                `json:"fromWalletId"`
	ToWalletID    string                `json:"toWalletId"`
	Amount        int64                 `json:"amount"`
	FailureReason string                `json:"failureReason,omitempty"`
}

// CreateTransfer runs the transfer for cmd at most once per idempotency key.
//
// Outcomes:
//   - (Result{201}, nil): transfer PROCESSED. Stored and replayed.
//   - (Result{402}, nil): insufficient funds, transfer FAILED. Stored and replayed.
//   - (Result{}, ErrInvalidInput): 400. Nothing stored.
//   - (Result{}, ErrWalletNotFound): 404. Transaction rolled back, nothing stored.
//   - (Result{}, ErrIdempotencyConflict): 422. Same key, different body. Nothing changed.
func (s *TransferService) CreateTransfer(ctx context.Context, cmd CreateTransferCommand) (Result, error) {
	// Step 1: validate and hash before touching the database.
	if err := domain.ValidateIdempotencyKey(cmd.IdempotencyKey); err != nil {
		return Result{}, err
	}
	transfer, err := domain.NewTransfer(cmd.FromWalletID, cmd.ToWalletID, cmd.Amount)
	if err != nil {
		return Result{}, err
	}
	hash, err := requestHash(cmd)
	if err != nil {
		return Result{}, err
	}

	var result Result
	err = s.uow.Within(ctx, func(r Repositories) error {
		// Step 2: claim the key in this transaction. A unique violation (ErrIdempotencyKeyExists)
		// rolls the transaction back, and the caller replays the stored outcome instead.
		if err := r.Idempotency.Claim(ctx, cmd.IdempotencyKey, hash); err != nil {
			return err
		}

		// Step 3: lock both wallets, in ascending ID order, FOR UPDATE.
		wallets, err := lockWallets(ctx, r.Wallets, transfer.FromWalletID, transfer.ToWalletID)
		if err != nil {
			return err
		}
		from, to := wallets[transfer.FromWalletID], wallets[transfer.ToWalletID]

		// Steps 4 and 5: decide the outcome while holding the locks.
		status := statusProcessed
		if err := from.Debit(transfer.Amount); errors.Is(err, domain.ErrInsufficientFunds) {
			// Step 4: record the FAILED transfer. Balances and ledger are not touched.
			status = statusFailed
			if err := transfer.MarkFailed(domain.FailureInsufficientFunds); err != nil {
				return err
			}
			if err := r.Transfers.Create(ctx, transfer); err != nil {
				return err
			}
		} else if err != nil {
			return err
		} else {
			// Step 5: the debit already succeeded in memory. Credit the destination, record
			// the PROCESSED transfer, persist both balances, then write the DEBIT and CREDIT rows.
			if err := to.Credit(transfer.Amount); err != nil {
				return err
			}
			if err := transfer.MarkProcessed(); err != nil {
				return err
			}
			if err := r.Transfers.Create(ctx, transfer); err != nil {
				return err
			}
			if err := r.Wallets.SetBalance(ctx, from.ID, from.Balance); err != nil {
				return err
			}
			if err := r.Wallets.SetBalance(ctx, to.ID, to.Balance); err != nil {
				return err
			}
			entries, err := domain.NewTransferEntries(transfer)
			if err != nil {
				return err
			}
			if err := r.Ledger.CreateEntries(ctx, entries); err != nil {
				return err
			}
		}

		// Step 6: store the response in the same transaction, so a committed transfer always has one.
		body, err := json.Marshal(newTransferResponse(transfer))
		if err != nil {
			return fmt.Errorf("encode response: %w", err)
		}
		if err := r.Idempotency.Complete(ctx, cmd.IdempotencyKey, transfer.ID, status, body); err != nil {
			return err
		}

		// Step 7: returning nil commits. Any error above rolls everything back.
		result = Result{StatusCode: status, Body: body}
		return nil
	})
	if errors.Is(err, domain.ErrIdempotencyKeyExists) {
		return s.replay(ctx, cmd.IdempotencyKey, hash)
	}
	if err != nil {
		return Result{}, err
	}
	return result, nil
}

// lockWallets locks both wallets and returns them by ID. It returns ErrWalletNotFound
// unless both exist.
func lockWallets(ctx context.Context, wallets WalletRepository, fromID, toID string) (map[string]*domain.Wallet, error) {
	rows, err := wallets.LockByIDs(ctx, []string{fromID, toID})
	if err != nil {
		return nil, err
	}
	byID := make(map[string]*domain.Wallet, len(rows))
	for i := range rows {
		byID[rows[i].ID] = &rows[i]
	}
	if byID[fromID] == nil || byID[toID] == nil {
		return nil, domain.ErrWalletNotFound
	}
	return byID, nil
}

// replay reads the stored outcome in a new transaction (DESIGN.md §7). A different request
// hash means the key was reused with a different body, so it returns ErrIdempotencyConflict.
func (s *TransferService) replay(ctx context.Context, key, hash string) (Result, error) {
	var rec *domain.IdempotencyRecord
	err := s.uow.Within(ctx, func(r Repositories) error {
		var err error
		rec, err = r.Idempotency.Find(ctx, key)
		return err
	})
	if err != nil {
		return Result{}, err
	}
	if rec.RequestHash != hash {
		return Result{}, domain.ErrIdempotencyConflict
	}
	if !rec.Completed() {
		// Should not happen: a committed claim stores its response in the same transaction (DESIGN.md §6 step 6).
		return Result{}, errors.New("idempotency record committed without a stored response")
	}
	return Result{StatusCode: *rec.ResponseStatus, Body: rec.ResponseBody}, nil
}

func newTransferResponse(t *domain.Transfer) transferResponse {
	return transferResponse{
		TransferID:    t.ID,
		Status:        t.Status,
		FromWalletID:  t.FromWalletID,
		ToWalletID:    t.ToWalletID,
		Amount:        t.Amount,
		FailureReason: t.FailureReason,
	}
}

// requestHash is the SHA-256 of the canonical request body, excluding the idempotency key
// (DESIGN.md §6 step 1). It is 64 hex characters, matching request_hash VARCHAR(64).
func requestHash(cmd CreateTransferCommand) (string, error) {
	canonical, err := json.Marshal(struct {
		FromWalletID string `json:"fromWalletId"`
		ToWalletID   string `json:"toWalletId"`
		Amount       int64  `json:"amount"`
	}{cmd.FromWalletID, cmd.ToWalletID, cmd.Amount})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(canonical)
	return hex.EncodeToString(sum[:]), nil
}
