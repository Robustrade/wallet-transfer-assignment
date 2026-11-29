package service_test

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/domain"
	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/service"
	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/testutil/testdb"
)

const sameKeyWorkers = 50

// C6: one request, sent 50 times at once (a client retrying aggressively).
func TestConcurrentIdempotency_SameRequestExecutesOnce(t *testing.T) {
	e := newEnv(t, testdb.WithMaxConns(sameKeyWorkers+10)).withService(service.WithHooks(widen(5 * time.Millisecond)))
	outcomes := make([]outcome, sameKeyWorkers)
	race(sameKeyWorkers, func(i int) {
		res, err := e.svc.CreateTransfer(context.Background(), request("same-key", "a", "b", 100))
		outcomes[i] = outcome{res, err}
	})

	fresh := 0
	var first service.Result
	for i, o := range outcomes {
		if o.err != nil {
			t.Fatalf("worker %d: %v", i, o.err)
		}
		if !o.res.Replayed {
			fresh++
		}
		if i == 0 {
			first = o.res
			continue
		}
		if o.res.Status != first.Status || !bytes.Equal(o.res.Body, first.Body) {
			t.Fatalf("worker %d got a different response:\n%s\n%s", i, o.res.Body, first.Body)
		}
	}
	if fresh != 1 || first.Status != http.StatusCreated {
		t.Fatalf("%d executions (status %d), want exactly one 201", fresh, first.Status)
	}
	if n := e.count(t, `SELECT count(*) FROM transfers WHERE idempotency_key = 'same-key'`); n != 1 {
		t.Fatalf("%d transfers, want 1", n)
	}
	if n := e.count(t, `SELECT count(*) FROM ledger_entries e JOIN transfers t ON t.id = e.transfer_id
	                    WHERE t.idempotency_key = 'same-key'`); n != 2 {
		t.Fatalf("%d ledger entries, want 2", n)
	}
	if e.balance(t, "a") != 900 {
		t.Fatalf("a = %d, want 900", e.balance(t, "a"))
	}
}

// C7: one key, 50 different amounts at once. Exactly one wins; every other
// request is a different payload under that key and is rejected.
func TestConcurrentIdempotency_DifferentPayloadsOneWinner(t *testing.T) {
	e := newEnv(t, testdb.WithMaxConns(sameKeyWorkers+10)).withService(service.WithHooks(widen(5 * time.Millisecond)))
	outcomes := make([]outcome, sameKeyWorkers)
	race(sameKeyWorkers, func(i int) {
		res, err := e.svc.CreateTransfer(context.Background(), request("contested", "a", "b", int64(i+1)))
		outcomes[i] = outcome{res, err}
	})

	winners, rejected := 0, 0
	var winningAmount int64
	for i, o := range outcomes {
		switch {
		case o.err == nil && o.res.Status == http.StatusCreated && !o.res.Replayed:
			winners++
			winningAmount = int64(i + 1)
		case errors.Is(o.err, domain.ErrIdempotencyKeyReused):
			rejected++
		default:
			t.Fatalf("worker %d: unexpected outcome %d %v", i, o.res.Status, o.err)
		}
	}
	if winners != 1 || rejected != sameKeyWorkers-1 {
		t.Fatalf("winners=%d rejected=%d, want 1 and %d", winners, rejected, sameKeyWorkers-1)
	}
	if got := e.balance(t, "a"); got != 1000-winningAmount {
		t.Fatalf("a = %d, want %d (only the winner's amount moved)", got, 1000-winningAmount)
	}
}

// C8: the same key raced while the outcome is a failure: everyone gets the
// one stored failure, and no money moves.
func TestConcurrentIdempotency_SharedFailure(t *testing.T) {
	e := newEnv(t, testdb.WithMaxConns(sameKeyWorkers+10)).withService(service.WithHooks(widen(5 * time.Millisecond)))
	outcomes := make([]outcome, sameKeyWorkers)
	race(sameKeyWorkers, func(i int) {
		res, err := e.svc.CreateTransfer(context.Background(), request("broke", "b", "a", 10)) // b is empty
		outcomes[i] = outcome{res, err}
	})

	for i, o := range outcomes {
		if o.err != nil || o.res.Status != http.StatusUnprocessableEntity || !bytes.Equal(o.res.Body, outcomes[0].res.Body) {
			t.Fatalf("worker %d: %d %v, want the same stored 422", i, o.res.Status, o.err)
		}
	}
	if n := e.count(t, `SELECT count(*) FROM transfers WHERE idempotency_key = 'broke' AND status = 'FAILED'`); n != 1 {
		t.Fatalf("%d FAILED transfers, want 1", n)
	}
	if e.balance(t, "a") != 1000 || e.balance(t, "b") != 0 {
		t.Fatal("a shared failure must not move money")
	}
}
