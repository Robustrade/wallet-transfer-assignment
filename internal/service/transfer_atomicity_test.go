package service_test

import (
	"context"
	"errors"
	"testing"

	"github.com/Robustrade/wallet-transfer-assignment/internal/domain"
	"github.com/Robustrade/wallet-transfer-assignment/internal/repository/postgres"
	"github.com/Robustrade/wallet-transfer-assignment/internal/service"
)

var errInjected = errors.New("injected failure")

// failingLedger performs the real insert and then reports failure, so the rows exist
// inside the transaction when it has to roll back.
type failingLedger struct{ service.LedgerRepository }

func (l failingLedger) CreateEntries(ctx context.Context, entries []domain.LedgerEntry) error {
	if err := l.LedgerRepository.CreateEntries(ctx, entries); err != nil {
		return err
	}
	return errInjected
}

// failingIdempotency performs the real Complete and then reports failure.
type failingIdempotency struct{ service.IdempotencyRepository }

func (i failingIdempotency) Complete(ctx context.Context, key string, transferID int64, status int, body []byte) error {
	if err := i.IdempotencyRepository.Complete(ctx, key, transferID, status, body); err != nil {
		return err
	}
	return errInjected
}

// injectingUnitOfWork wraps the real PostgreSQL unit of work and swaps in a failing
// repository, so the failure happens inside the real transaction.
type injectingUnitOfWork struct {
	inner        service.UnitOfWork
	failLedger   bool
	failComplete bool
}

func (u injectingUnitOfWork) Within(ctx context.Context, fn func(service.Repositories) error) error {
	return u.inner.Within(ctx, func(r service.Repositories) error {
		if u.failLedger {
			r.Ledger = failingLedger{r.Ledger}
		}
		if u.failComplete {
			r.Idempotency = failingIdempotency{r.Idempotency}
		}
		return fn(r)
	})
}

func TestCreateTransfer_FailureAfterWritesRollsBackAndRetrySucceeds(t *testing.T) {
	tests := []struct {
		name string
		uow  func(inner service.UnitOfWork) injectingUnitOfWork
	}{
		{"ledger insert fails", func(in service.UnitOfWork) injectingUnitOfWork {
			return injectingUnitOfWork{inner: in, failLedger: true}
		}},
		{"response completion fails", func(in service.UnitOfWork) injectingUnitOfWork {
			return injectingUnitOfWork{inner: in, failComplete: true}
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := setup(t, map[string]int64{"w1": 1000, "w2": 0})
			failing := service.NewTransferService(tt.uow(postgres.NewUnitOfWork(f.pool)))

			_, err := failing.CreateTransfer(context.Background(), cmd("atomic-1", "w1", "w2", 100))
			if !errors.Is(err, errInjected) {
				t.Fatalf("err = %v, want injected failure", err)
			}

			// Every write made before the failure must be gone.
			if got := f.balance(t, "w1"); got != 1000 {
				t.Fatalf("w1 balance = %d after rollback, want 1000", got)
			}
			if got := f.balance(t, "w2"); got != 0 {
				t.Fatalf("w2 balance = %d after rollback, want 0", got)
			}
			if n := f.count(t, `SELECT count(*) FROM transfers`); n != 0 {
				t.Fatalf("transfers = %d after rollback, want 0", n)
			}
			if n := f.count(t, `SELECT count(*) FROM ledger_entries`); n != 0 {
				t.Fatalf("ledger rows = %d after rollback, want 0", n)
			}
			if n := f.count(t, `SELECT count(*) FROM idempotency_records`); n != 0 {
				t.Fatalf("idempotency rows = %d after rollback, want 0", n)
			}

			// The key was never stored, so the same key with the real service succeeds.
			res := mustCreate(t, f, cmd("atomic-1", "w1", "w2", 100))
			b := decodeBody(t, res)
			if res.StatusCode != 201 || b.Status != "PROCESSED" {
				t.Fatalf("retry status=%d body=%+v, want 201 PROCESSED", res.StatusCode, b)
			}
			if got := f.balance(t, "w1"); got != 900 {
				t.Fatalf("w1 balance after retry = %d, want 900", got)
			}
			if got := f.balance(t, "w2"); got != 100 {
				t.Fatalf("w2 balance after retry = %d, want 100", got)
			}
			if n := f.count(t, `SELECT count(*) FROM transfers`); n != 1 {
				t.Fatalf("transfers after retry = %d, want 1", n)
			}
			if n := f.count(t, `SELECT count(*) FROM ledger_entries WHERE transfer_id = $1`, b.TransferID); n != 2 {
				t.Fatalf("ledger rows after retry = %d, want 2", n)
			}
			if n := f.count(t, `SELECT count(*) FROM idempotency_records WHERE idempotent_key = 'atomic-1'`); n != 1 {
				t.Fatalf("idempotency rows after retry = %d, want 1", n)
			}
		})
	}
}
