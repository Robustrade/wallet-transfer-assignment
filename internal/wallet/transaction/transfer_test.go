package transaction_test

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"wallet-transfer-app/version1/internal/models"
	walletpersistancedb "wallet-transfer-app/version1/internal/wallet-persistance-db"
	"wallet-transfer-app/version1/internal/wallet/transaction"

	"github.com/google/uuid"
)

// ---------------------------------------------------------------------------
// Transfer execution
// ---------------------------------------------------------------------------

func TestTransfer_MovesMoneyBetweenWallets(t *testing.T) {
	svc := newService(t)
	a, b := wallet(t, 1000), wallet(t, 500)

	resp, err := svc.InitiateTransfer(context.Background(), transferReq(a, b, 300, "k1"))
	if err != nil {
		t.Fatalf("transfer: %v", err)
	}

	if resp.SourceAccountID != a || resp.DestinationAccountID != b || resp.Amount != 300 || resp.IdempotencyKey != "k1" {
		t.Errorf("response = %+v, want it to describe the requested transfer", resp)
	}
	if got := balance(t, a); got != 700 {
		t.Errorf("source balance = %d, want 700", got)
	}
	if got := balance(t, b); got != 800 {
		t.Errorf("destination balance = %d, want 800", got)
	}
}

// Every rejected transfer must leave balances and the ledger untouched, and a
// retry with the same key must get the same error.
func TestTransfer_RejectedTransfersHaveNoSideEffects(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(t *testing.T) (source, destination uuid.UUID, amount uint64)
		wantErr error
	}{
		{"zero amount", func(t *testing.T) (uuid.UUID, uuid.UUID, uint64) {
			return wallet(t, 1000), wallet(t, 0), 0
		}, transaction.ErrInvalidAmount},
		{"amount above the largest storable amount", func(t *testing.T) (uuid.UUID, uuid.UUID, uint64) {
			return wallet(t, 1000), wallet(t, 0), math.MaxInt64 + 1
		}, transaction.ErrAmountTooLarge},
		{"same source and destination", func(t *testing.T) (uuid.UUID, uuid.UUID, uint64) {
			a := wallet(t, 1000)
			return a, a, 100
		}, transaction.ErrSameAccount},
		{"source wallet does not exist", func(t *testing.T) (uuid.UUID, uuid.UUID, uint64) {
			return uuid.New(), wallet(t, 0), 100
		}, transaction.ErrAccountNotFound},
		{"destination wallet does not exist", func(t *testing.T) (uuid.UUID, uuid.UUID, uint64) {
			return wallet(t, 1000), uuid.New(), 100
		}, transaction.ErrAccountNotFound},
		{"insufficient funds", func(t *testing.T) (uuid.UUID, uuid.UUID, uint64) {
			return wallet(t, 99), wallet(t, 0), 100
		}, transaction.ErrInsufficientFunds},
		{"source wallet frozen", func(t *testing.T) (uuid.UUID, uuid.UUID, uint64) {
			return walletWith(t, 1000, "INR", "FROZEN"), wallet(t, 0), 100
		}, transaction.ErrAccountNotActive},
		{"destination wallet closed", func(t *testing.T) (uuid.UUID, uuid.UUID, uint64) {
			return wallet(t, 1000), walletWith(t, 0, "INR", "CLOSED"), 100
		}, transaction.ErrAccountNotActive},
		{"currency mismatch", func(t *testing.T) (uuid.UUID, uuid.UUID, uint64) {
			return wallet(t, 1000), walletWith(t, 0, "USD", "ACTIVE"), 100
		}, transaction.ErrCurrencyMismatch},
		{"destination balance would exceed the largest storable balance", func(t *testing.T) (uuid.UUID, uuid.UUID, uint64) {
			return wallet(t, 1000), wallet(t, math.MaxInt64-50), 100
		}, transaction.ErrBalanceLimitExceeded},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			svc := newService(t)
			source, destination, amount := tc.setup(t)
			before := map[uuid.UUID]uint64{}
			for _, id := range []uuid.UUID{source, destination} {
				if count(t, `SELECT count(*) FROM accounts WHERE account_id = $1`, id) == 1 {
					before[id] = balance(t, id)
				}
			}

			req := transferReq(source, destination, amount, "k-"+tc.name)
			if _, err := svc.InitiateTransfer(context.Background(), req); !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if _, err := svc.InitiateTransfer(context.Background(), req); !errors.Is(err, tc.wantErr) {
				t.Fatalf("retry: err = %v, want %v", err, tc.wantErr)
			}

			for id, want := range before {
				if got := balance(t, id); got != want {
					t.Errorf("wallet %s balance changed: %d -> %d", id, want, got)
				}
			}
			requireNoMoneyMoved(t)
		})
	}
}

// A crash or DB error halfway through (here: the CREDIT entry insert fails) must
// roll back everything, and a retry with the same key must then succeed exactly once.
func TestTransfer_IsAtomicWhenAStepFailsMidway(t *testing.T) {
	svc := newService(t)
	ctx := context.Background()
	a, b := wallet(t, 1000), wallet(t, 500)

	_, err := pool.Exec(ctx, `
		CREATE FUNCTION fail_credit() RETURNS trigger LANGUAGE plpgsql AS
			$$ BEGIN RAISE EXCEPTION 'simulated failure while writing the CREDIT entry'; END $$;
		CREATE TRIGGER fail_credit BEFORE INSERT ON ledger_entries
			FOR EACH ROW WHEN (NEW.entry_type = 'CREDIT') EXECUTE FUNCTION fail_credit();`)
	if err != nil {
		t.Fatalf("install failing trigger: %v", err)
	}
	removeTrigger := func() {
		_, _ = pool.Exec(ctx, `DROP TRIGGER IF EXISTS fail_credit ON ledger_entries; DROP FUNCTION IF EXISTS fail_credit()`)
	}
	t.Cleanup(removeTrigger)

	if _, err := svc.InitiateTransfer(ctx, transferReq(a, b, 300, "k1")); err == nil {
		t.Fatal("transfer succeeded although writing the CREDIT entry failed")
	}
	if got := balance(t, a); got != 1000 {
		t.Errorf("source balance = %d after failed transfer, want 1000 (debit not rolled back)", got)
	}
	if got := balance(t, b); got != 500 {
		t.Errorf("destination balance = %d after failed transfer, want 500", got)
	}
	requireNoMoneyMoved(t)

	removeTrigger()
	if _, err := svc.InitiateTransfer(ctx, transferReq(a, b, 300, "k1")); err != nil {
		t.Fatalf("retry after the failure: %v", err)
	}
	if got := balance(t, a); got != 700 {
		t.Errorf("source balance after retry = %d, want 700", got)
	}
	requireLedgerConsistent(t, map[uuid.UUID]uint64{a: 1000, b: 500})
}

// ---------------------------------------------------------------------------
// Double-entry ledger
// ---------------------------------------------------------------------------

func TestLedger_TransferWritesOneDebitAndOneCredit(t *testing.T) {
	svc := newService(t)
	a, b := wallet(t, 1000), wallet(t, 500)

	if _, err := svc.InitiateTransfer(context.Background(), transferReq(a, b, 300, "k1")); err != nil {
		t.Fatalf("transfer: %v", err)
	}
	txn := storedTransfer(t, "k1")
	if txn == nil {
		t.Fatal("no transfer recorded")
	}

	rows, err := pool.Query(context.Background(), `
		SELECT e.account_id, e.entry_type, e.amount, e.currency
		FROM ledger_entries e JOIN ledger_transactions lt USING (ledger_transaction_id)
		WHERE lt.transaction_id = $1 ORDER BY e.entry_type DESC`, txn.TransactionID)
	if err != nil {
		t.Fatal(err)
	}
	type entry struct {
		Wallet   uuid.UUID
		Type     string
		Amount   uint64
		Currency string
	}
	var got []entry
	for rows.Next() {
		var e entry
		if err := rows.Scan(&e.Wallet, &e.Type, &e.Amount, &e.Currency); err != nil {
			t.Fatal(err)
		}
		got = append(got, e)
	}
	want := []entry{
		{a, walletpersistancedb.EntryTypeDebit, 300, "INR"},
		{b, walletpersistancedb.EntryTypeCredit, 300, "INR"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ledger entries =\n  %+v\nwant\n  %+v", got, want)
	}
}

// Random transfers between four wallets, all at once: whatever succeeds or fails,
// the ledger must balance and agree with every wallet's balance.
func TestLedger_StaysConsistentUnderConcurrentRandomTransfers(t *testing.T) {
	svc := newService(t)
	wallets := []uuid.UUID{wallet(t, 1000), wallet(t, 1000), wallet(t, 1000), wallet(t, 1000)}
	start := map[uuid.UUID]uint64{}
	for _, w := range wallets {
		start[w] = 1000
	}

	var wg sync.WaitGroup
	errs := make(chan error, 200)
	for i := range 200 {
		source := rand.IntN(len(wallets))
		destination := (source + 1 + rand.IntN(len(wallets)-1)) % len(wallets)
		amount := uint64(1 + rand.IntN(300))
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := svc.InitiateTransfer(context.Background(), transferReq(wallets[source], wallets[destination], amount, fmt.Sprintf("k%d", i)))
			if err != nil && !errors.Is(err, transaction.ErrInsufficientFunds) {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("unexpected transfer error: %v", err)
	}

	var total uint64
	for _, w := range wallets {
		total += balance(t, w)
	}
	if total != 4000 {
		t.Errorf("sum of balances = %d, want 4000 (money created or destroyed)", total)
	}
	requireLedgerConsistent(t, start)
}

// ---------------------------------------------------------------------------
// Idempotency
// ---------------------------------------------------------------------------

func TestIdempotency_RetryReturnsOriginalResultWithoutTransferringAgain(t *testing.T) {
	svc := newService(t)
	a, b := wallet(t, 1000), wallet(t, 500)
	ctx := context.Background()

	first, err := svc.InitiateTransfer(ctx, transferReq(a, b, 300, "k1"))
	if err != nil {
		t.Fatalf("first request: %v", err)
	}
	retry, err := svc.InitiateTransfer(ctx, transferReq(a, b, 300, "k1"))
	if err != nil {
		t.Fatalf("retry: %v", err)
	}

	if !reflect.DeepEqual(first, retry) {
		t.Errorf("retry response = %+v, want the original %+v", retry, first)
	}
	if n := count(t, `SELECT count(*) FROM transactions`); n != 1 {
		t.Errorf("transfers recorded = %d, want 1", n)
	}
	if got := balance(t, a); got != 700 {
		t.Errorf("source balance = %d, want 700 (debited once)", got)
	}
	requireLedgerConsistent(t, map[uuid.UUID]uint64{a: 1000, b: 500})
}

// Duplicate deliveries of one request arriving at the same moment must still
// execute once; every caller gets the same result.
func TestIdempotency_ConcurrentDuplicatesExecuteOnce(t *testing.T) {
	svc := newService(t)
	a, b := wallet(t, 1000), wallet(t, 500)

	const n = 20
	resps := make([]*models.TransferResponse, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resps[i], errs[i] = svc.InitiateTransfer(context.Background(), transferReq(a, b, 300, "same-key"))
		}()
	}
	wg.Wait()

	for i := range n {
		if errs[i] != nil {
			t.Fatalf("request %d: %v", i, errs[i])
		}
		if !reflect.DeepEqual(resps[i], resps[0]) {
			t.Errorf("request %d got %+v, request 0 got %+v", i, resps[i], resps[0])
		}
	}
	if got := count(t, `SELECT count(*) FROM transactions`); got != 1 {
		t.Errorf("transfers recorded = %d, want 1", got)
	}
	if got := balance(t, a); got != 700 {
		t.Errorf("source balance = %d, want 700 (debited once)", got)
	}
	requireLedgerConsistent(t, map[uuid.UUID]uint64{a: 1000, b: 500})
}

// A retry of a transfer that failed for insufficient funds must still fail, with
// the same error, even if the wallet was topped up since.
func TestIdempotency_RetryOfFailedTransferStaysFailed(t *testing.T) {
	svc := newService(t)
	a, b := wallet(t, 100), wallet(t, 0)
	ctx := context.Background()

	if _, err := svc.InitiateTransfer(ctx, transferReq(a, b, 500, "k1")); !errors.Is(err, transaction.ErrInsufficientFunds) {
		t.Fatalf("first request: err = %v, want %v", err, transaction.ErrInsufficientFunds)
	}

	setBalance(t, a, 1000) // wallet topped up before the client retries

	if _, err := svc.InitiateTransfer(ctx, transferReq(a, b, 500, "k1")); !errors.Is(err, transaction.ErrInsufficientFunds) {
		t.Errorf("retry: err = %v, want %v", err, transaction.ErrInsufficientFunds)
	}
	if got := balance(t, b); got != 0 {
		t.Errorf("destination balance = %d, want 0 (retry must not execute the transfer)", got)
	}
	requireNoMoneyMoved(t)
}

// Reusing a key for a different transfer is a client bug: reject it rather than
// silently returning the result of an unrelated transfer.
func TestIdempotency_KeyReusedForDifferentTransferIsRejected(t *testing.T) {
	svc := newService(t)
	a, b := wallet(t, 1000), wallet(t, 500)
	ctx := context.Background()

	if _, err := svc.InitiateTransfer(ctx, transferReq(a, b, 100, "k1")); err != nil {
		t.Fatalf("first request: %v", err)
	}
	if _, err := svc.InitiateTransfer(ctx, transferReq(a, b, 200, "k1")); err == nil {
		t.Error("same key with a different amount was accepted, want an error")
	}
	if got := balance(t, a); got != 900 {
		t.Errorf("source balance = %d, want 900 (only the first transfer applied)", got)
	}
}

// Without a key there is nothing to deduplicate on; an empty key must not
// make unrelated requests collide with each other.
func TestIdempotency_MissingKeyIsRejected(t *testing.T) {
	svc := newService(t)
	a, b := wallet(t, 1000), wallet(t, 500)

	if _, err := svc.InitiateTransfer(context.Background(), transferReq(a, b, 100, "")); err == nil {
		t.Error("transfer without an idempotency key was accepted, want an error")
	}
	if got := balance(t, a); got != 1000 {
		t.Errorf("source balance = %d, want 1000", got)
	}
	requireNoMoneyMoved(t)
}

// A blank, over-long or unprintable key is rejected before anything is stored; a key of the
// largest allowed length (255 characters, not bytes) is accepted.
func TestIdempotency_InvalidKeyIsRejected(t *testing.T) {
	tests := []struct {
		name    string
		key     string
		wantErr error
	}{
		{"only spaces", "   ", transaction.ErrMissingIdempotencyKey},
		{"only whitespace", " \t\n", transaction.ErrMissingIdempotencyKey},
		{"256 characters", strings.Repeat("k", 256), transaction.ErrIdempotencyKeyTooLong},
		{"256 multi-byte characters", strings.Repeat("é", 256), transaction.ErrIdempotencyKeyTooLong},
		{"NUL character", "a\x00b", transaction.ErrInvalidIdempotencyKey},
		{"other control character", "a\x1bb", transaction.ErrInvalidIdempotencyKey},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			svc := newService(t)
			a, b := wallet(t, 1000), wallet(t, 500)

			if _, err := svc.InitiateTransfer(context.Background(), transferReq(a, b, 100, tc.key)); !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if got := balance(t, a); got != 1000 {
				t.Errorf("source balance = %d, want 1000", got)
			}
			if n := count(t, `SELECT count(*) FROM transactions`); n != 0 {
				t.Errorf("transfers recorded = %d, want 0", n)
			}
		})
	}
}

func TestIdempotency_LongestKeyIsAccepted(t *testing.T) {
	for _, key := range []string{strings.Repeat("k", 255), strings.Repeat("é", 255)} {
		svc := newService(t)
		a, b := wallet(t, 1000), wallet(t, 500)

		if _, err := svc.InitiateTransfer(context.Background(), transferReq(a, b, 100, key)); err != nil {
			t.Errorf("key of %d bytes: %v", len(key), err)
		}
	}
}

// ---------------------------------------------------------------------------
// Transfer states: PENDING -> PROCESSED | FAILED
// ---------------------------------------------------------------------------

func TestTransferState_SuccessfulTransferEndsProcessed(t *testing.T) {
	svc := newService(t)
	a, b := wallet(t, 1000), wallet(t, 500)

	resp, err := svc.InitiateTransfer(context.Background(), transferReq(a, b, 300, "k1"))
	if err != nil {
		t.Fatalf("transfer: %v", err)
	}
	if resp.Status != "PROCESSED" {
		t.Errorf("response status = %q, want PROCESSED", resp.Status)
	}
	if txn := storedTransfer(t, "k1"); txn == nil || txn.Status != "PROCESSED" {
		t.Errorf("stored transfer = %+v, want status PROCESSED", txn)
	}
}

func TestTransferState_RejectedTransferEndsFailed(t *testing.T) {
	svc := newService(t)
	a, b := wallet(t, 100), wallet(t, 0)

	if _, err := svc.InitiateTransfer(context.Background(), transferReq(a, b, 500, "k1")); !errors.Is(err, transaction.ErrInsufficientFunds) {
		t.Fatalf("err = %v, want %v", err, transaction.ErrInsufficientFunds)
	}
	txn := storedTransfer(t, "k1")
	if txn == nil || txn.Status != "FAILED" || txn.FailureReason == nil || *txn.FailureReason != "INSUFFICIENT_FUNDS" {
		t.Errorf("stored transfer = %+v, want status FAILED with failure reason INSUFFICIENT_FUNDS", txn)
	}
}

func TestTransferState_BalanceLimitEndsFailed(t *testing.T) {
	svc := newService(t)
	a, b := wallet(t, 1000), wallet(t, math.MaxInt64)

	if _, err := svc.InitiateTransfer(context.Background(), transferReq(a, b, 1, "k1")); !errors.Is(err, transaction.ErrBalanceLimitExceeded) {
		t.Fatalf("err = %v, want %v", err, transaction.ErrBalanceLimitExceeded)
	}
	txn := storedTransfer(t, "k1")
	if txn == nil || txn.Status != "FAILED" || txn.FailureReason == nil || *txn.FailureReason != "BALANCE_LIMIT_EXCEEDED" {
		t.Errorf("stored transfer = %+v, want status FAILED with failure reason BALANCE_LIMIT_EXCEEDED", txn)
	}
}

// PROCESSED and FAILED are final: a late or duplicate status update must not
// move a transfer out of them.
func TestTransferState_FinalStatesCannotChange(t *testing.T) {
	svc := newService(t)
	a, b := wallet(t, 1000), wallet(t, 500)
	ctx := context.Background()

	if _, err := svc.InitiateTransfer(ctx, transferReq(a, b, 300, "k1")); err != nil {
		t.Fatalf("transfer: %v", err)
	}
	txn := storedTransfer(t, "k1")
	if txn == nil {
		t.Fatal("no transfer recorded")
	}
	finalStatus := txn.Status

	store := walletpersistancedb.NewStore(pool)
	for _, next := range []string{"FAILED", "PENDING"} {
		if err := store.Transactions.UpdateStatus(ctx, txn.TransactionID, next); err == nil {
			t.Errorf("%s -> %s was allowed, want an error", finalStatus, next)
		}
	}
	if got := storedTransfer(t, "k1").Status; got != finalStatus {
		t.Errorf("status = %q, want it to stay %q", got, finalStatus)
	}
}

// ---------------------------------------------------------------------------
// Concurrency
// ---------------------------------------------------------------------------

// 50 transfers of 100 race to debit a wallet holding 1000: exactly 10 may succeed.
func TestConcurrency_NoDoubleSpending(t *testing.T) {
	svc := newService(t)
	a, b := wallet(t, 1000), wallet(t, 0)

	const n = 50
	var wg sync.WaitGroup
	var mu sync.Mutex
	succeeded, insufficient := 0, 0
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := svc.InitiateTransfer(context.Background(), transferReq(a, b, 100, fmt.Sprintf("k%d", i)))
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				succeeded++
			case errors.Is(err, transaction.ErrInsufficientFunds):
				insufficient++
			default:
				t.Errorf("unexpected error: %v", err)
			}
		}()
	}
	wg.Wait()

	if succeeded != 10 || insufficient != 40 {
		t.Errorf("succeeded = %d, insufficient funds = %d; want 10 and 40", succeeded, insufficient)
	}
	if got := balance(t, a); got != 0 {
		t.Errorf("source balance = %d, want 0", got)
	}
	if got := balance(t, b); got != 1000 {
		t.Errorf("destination balance = %d, want 1000", got)
	}
	requireLedgerConsistent(t, map[uuid.UUID]uint64{a: 1000, b: 0})
}

// A->B and B->A at the same time is the classic deadlock; every transfer must succeed.
func TestConcurrency_OppositeDirectionTransfersDoNotDeadlock(t *testing.T) {
	svc := newService(t)
	a, b := wallet(t, 1000), wallet(t, 1000)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	var wg sync.WaitGroup
	for i := range 25 {
		for _, dir := range [][2]uuid.UUID{{a, b}, {b, a}} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				key := fmt.Sprintf("%s-%s-%d", dir[0], dir[1], i)
				if _, err := svc.InitiateTransfer(ctx, transferReq(dir[0], dir[1], 10, key)); err != nil {
					t.Errorf("transfer %s: %v", key, err)
				}
			}()
		}
	}
	wg.Wait()

	if got := count(t, `SELECT count(*) FROM ledger_transactions`); got != 50 {
		t.Errorf("completed transfers = %d, want 50", got)
	}
	if ga, gb := balance(t, a), balance(t, b); ga != 1000 || gb != 1000 {
		t.Errorf("balances = %d, %d; want 1000, 1000", ga, gb)
	}
	requireLedgerConsistent(t, map[uuid.UUID]uint64{a: 1000, b: 1000})
}
