package service_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"

	"pgregory.net/rapid"

	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/domain"
	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/repository/postgres"
	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/service"
	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/testutil/invariants"
	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/testutil/testdb"
)

// model is the reference implementation: a few maps and no concurrency.
type model struct {
	balance map[domain.WalletID]int64
	stored  map[string]storedOutcome // by idempotency key
}

type storedOutcome struct {
	fingerprint string
	status      int
	body        []byte // the real service's first response, for byte comparison
}

type expectation int

const (
	expectInvalid   expectation = iota // rejected, nothing stored
	expectReused                       // same key, different request
	expectReplay                       // same key, same request
	expectProcessed                    // 201
	expectFailed                       // 422 insufficient funds
)

func (m *model) expect(req domain.TransferRequest) expectation {
	if req.FromWalletID == req.ToWalletID {
		return expectInvalid
	}
	if s, ok := m.stored[req.IdempotencyKey]; ok {
		if s.fingerprint == domain.Fingerprint(req) {
			return expectReplay
		}
		return expectReused
	}
	if m.balance[req.FromWalletID] >= req.Amount {
		return expectProcessed
	}
	return expectFailed
}

// TestModel_RandomSequencesMatchTheReferenceModel generates random
// sequences of transfers that reuse a small set of keys, wallets and
// amounts (so replays, key reuse, overdrafts and self-transfers all
// happen), runs them against the real service and compares every
// response and every balance with the model. On failure rapid shrinks
// the sequence to a minimal one and prints how to replay it.
func TestModel_RandomSequencesMatchTheReferenceModel(t *testing.T) {
	ids := []domain.WalletID{"w0", "w1", "w2", "w3"}
	keys := []string{"k0", "k1", "k2", "k3", "k4", "k5"}
	ctx := context.Background()

	rapid.Check(t, func(rt *rapid.T) {
		// One database per iteration, released at the end of it: rapid runs
		// hundreds of iterations when shrinking a failure, and keeping every
		// database open until the test ends could exhaust max_connections.
		db, release := testdb.Open(t) //nolint:contextcheck // testdb owns its setup context; nothing to propagate here
		defer release()
		store := postgres.NewStore(db)
		svc := service.NewTransferService(postgres.ServiceStore{Store: store})
		if _, err := svc.CreateWallet(ctx, "system_usd", domain.WalletKindSystem, "USD"); err != nil {
			rt.Fatal(err)
		}
		m := &model{balance: map[domain.WalletID]int64{}, stored: map[string]storedOutcome{}}
		for _, id := range ids {
			if _, err := svc.CreateWallet(ctx, id, domain.WalletKindUser, "USD"); err != nil {
				rt.Fatal(err)
			}
			if _, err := svc.Fund(ctx, "seed-"+string(id), id, 500); err != nil {
				rt.Fatal(err)
			}
			m.balance[id] = 500
		}

		steps := rapid.IntRange(1, 25).Draw(rt, "steps")
		for i := range steps {
			req := request(
				rapid.SampledFrom(keys).Draw(rt, "key"),
				rapid.SampledFrom(ids).Draw(rt, "from"),
				rapid.SampledFrom(ids).Draw(rt, "to"),
				rapid.Int64Range(1, 700).Draw(rt, "amount"),
			)
			want := m.expect(req)
			got, err := svc.CreateTransfer(ctx, req)
			step := fmt.Sprintf("step %d %s %s->%s %d", i, req.IdempotencyKey, req.FromWalletID, req.ToWalletID, req.Amount)

			switch want {
			case expectInvalid:
				var ve *domain.ValidationError
				if !errors.As(err, &ve) {
					rt.Fatalf("%s: want a validation error, got %d %v", step, got.Status, err)
				}
			case expectReused:
				if !errors.Is(err, domain.ErrIdempotencyKeyReused) {
					rt.Fatalf("%s: want key reuse rejected, got %d %v", step, got.Status, err)
				}
			case expectReplay:
				s := m.stored[req.IdempotencyKey]
				if err != nil || !got.Replayed || got.Status != s.status || !bytes.Equal(got.Body, s.body) {
					rt.Fatalf("%s: want replay of %d, got %d replayed=%v %v", step, s.status, got.Status, got.Replayed, err)
				}
			case expectProcessed, expectFailed:
				wantStatus := http.StatusCreated
				if want == expectFailed {
					wantStatus = http.StatusUnprocessableEntity
				}
				if err != nil || got.Replayed || got.Status != wantStatus {
					rt.Fatalf("%s: want fresh %d, got %d replayed=%v %v", step, wantStatus, got.Status, got.Replayed, err)
				}
				if want == expectProcessed {
					m.balance[req.FromWalletID] -= req.Amount
					m.balance[req.ToWalletID] += req.Amount
				}
				m.stored[req.IdempotencyKey] = storedOutcome{domain.Fingerprint(req), got.Status, got.Body}
			}

			for _, id := range ids {
				w, err := store.GetWallet(ctx, id)
				if err != nil {
					rt.Fatal(err)
				}
				if w.Balance != m.balance[id] {
					rt.Fatalf("%s: %s = %d, model says %d", step, id, w.Balance, m.balance[id])
				}
			}
		}
		if v := invariants.Violations(ctx, db); len(v) > 0 {
			rt.Fatalf("ledger invariants broken: %v", v)
		}
	})
}
