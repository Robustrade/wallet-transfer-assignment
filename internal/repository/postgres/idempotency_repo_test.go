package postgres_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/repository/postgres"
	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/testutil/invariants"
	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/testutil/testdb"
)

var hashA, hashB = strings.Repeat("a", 64), strings.Repeat("b", 64)

func claimAndComplete(ctx context.Context, tx *postgres.Tx, key, hash string, status int, body string) (bool, error) {
	claimed, err := tx.ClaimIdempotencyKey(ctx, key, hash)
	if err != nil || !claimed {
		return claimed, err
	}
	return true, tx.CompleteIdempotencyRecord(ctx, key, status, []byte(body), "")
}

func TestIdempotency_ClaimCompleteAndLoad(t *testing.T) {
	db := testdb.New(t)
	store := postgres.NewStore(db)
	ctx := context.Background()

	err := store.WithinTx(ctx, func(ctx context.Context, tx *postgres.Tx) error {
		claimed, err := claimAndComplete(ctx, tx, "k1", hashA, 422, `{"code":"currency_mismatch"}`)
		if !claimed {
			t.Error("first claim should succeed")
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	err = store.WithinTx(ctx, func(ctx context.Context, tx *postgres.Tx) error {
		claimed, err := tx.ClaimIdempotencyKey(ctx, "k1", hashB)
		if err != nil {
			return err
		}
		if claimed {
			t.Error("second claim of the same key must not succeed")
		}
		rec, err := tx.GetIdempotencyRecord(ctx, "k1")
		if err != nil {
			return err
		}
		if rec.RequestHash != hashA || rec.ResponseStatus != 422 || rec.TransferID != "" ||
			!strings.Contains(string(rec.ResponseBody), "currency_mismatch") {
			t.Errorf("unexpected record %+v", rec)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	invariants.Assert(t, db)
}

func TestIdempotency_CompleteRequiresAClaim(t *testing.T) {
	store := postgres.NewStore(testdb.New(t))
	err := store.WithinTx(context.Background(), func(ctx context.Context, tx *postgres.Tx) error {
		return tx.CompleteIdempotencyRecord(ctx, "never-claimed", 201, []byte(`{}`), "")
	})
	if err == nil {
		t.Fatal("completing an unclaimed key must fail")
	}
}

func TestIdempotency_CompleteOnlyOnce(t *testing.T) {
	store := postgres.NewStore(testdb.New(t))
	err := store.WithinTx(context.Background(), func(ctx context.Context, tx *postgres.Tx) error {
		if _, err := claimAndComplete(ctx, tx, "k1", hashA, 201, `{}`); err != nil {
			return err
		}
		return tx.CompleteIdempotencyRecord(ctx, "k1", 500, []byte(`{}`), "")
	})
	if err == nil {
		t.Fatal("a completed record must not be overwritten")
	}
}

// A duplicate claim waits for the first transaction and then sees its
// outcome. This is what makes concurrent duplicates safe without an
// IN_PROGRESS state.
func TestIdempotency_ConcurrentClaimWaitsForTheFirstTransaction(t *testing.T) {
	for _, firstCommits := range []bool{true, false} {
		name := "first commits"
		if !firstCommits {
			name = "first rolls back"
		}
		t.Run(name, func(t *testing.T) {
			db := testdb.New(t)
			store := postgres.NewStore(db)
			ctx := context.Background()

			claimed := make(chan struct{})
			release := make(chan struct{})
			firstDone := make(chan error, 1)
			go func() {
				firstDone <- store.WithinTx(ctx, func(ctx context.Context, tx *postgres.Tx) error {
					if _, err := claimAndComplete(ctx, tx, "k1", hashA, 201, `{"first":true}`); err != nil {
						return err
					}
					close(claimed)
					<-release
					if !firstCommits {
						return errRollback
					}
					return nil
				})
			}()
			<-claimed

			type result struct {
				claimed bool
				status  int
				waited  time.Duration
			}
			secondDone := make(chan result, 1)
			go func() {
				start := time.Now()
				var r result
				err := store.WithinTx(ctx, func(ctx context.Context, tx *postgres.Tx) error {
					ok, err := claimAndComplete(ctx, tx, "k1", hashA, 201, `{"second":true}`)
					if err != nil {
						return err
					}
					r.claimed = ok
					if !ok {
						rec, err := tx.GetIdempotencyRecord(ctx, "k1")
						if err != nil {
							return err
						}
						r.status = rec.ResponseStatus
					}
					return nil
				})
				if err != nil {
					t.Error(err)
				}
				r.waited = time.Since(start)
				secondDone <- r
			}()

			select {
			case r := <-secondDone:
				t.Fatalf("second claim finished in %v without waiting for the first transaction (%+v)", r.waited, r)
			case <-time.After(300 * time.Millisecond):
				// Still blocked on the key, as expected.
			}
			close(release)
			if err := <-firstDone; err != nil && !errors.Is(err, errRollback) {
				t.Fatal(err)
			}
			r := <-secondDone

			if firstCommits && (r.claimed || r.status != 201) {
				t.Fatalf("after the first commit, second got claimed=%v status=%d; want a replay of 201", r.claimed, r.status)
			}
			if !firstCommits && !r.claimed {
				t.Fatal("after the first rollback, the second transaction should own the key")
			}
			invariants.Assert(t, db)
		})
	}
}
