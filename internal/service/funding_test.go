package service_test

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/domain"
)

func TestFund_CreditsFromTheSystemWallet(t *testing.T) {
	e := newEnv(t) // a = 1000, funded by the fixture
	res, err := e.svc.Fund(context.Background(), "seed-b", "b", 250)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != http.StatusCreated {
		t.Fatalf("status = %d, want 201", res.Status)
	}
	tr := decodeTransfer(t, res.Body)
	if tr.FromWalletID != "system_usd" || tr.Metadata["purpose"] != "funding" {
		t.Fatalf("unexpected funding transfer %s", res.Body)
	}
	if e.balance(t, "b") != 250 || e.balance(t, "system_usd") != -1250 {
		t.Fatalf("b = %d, system = %d; want 250 and -1250", e.balance(t, "b"), e.balance(t, "system_usd"))
	}
}

func TestFund_UsesTheSystemWalletOfTheWalletsCurrency(t *testing.T) {
	e := newEnv(t)
	if _, err := e.svc.Fund(context.Background(), "seed-eur", "eur", 70); err != nil {
		t.Fatal(err)
	}
	if e.balance(t, "eur") != 70 || e.balance(t, "system_eur") != -70 {
		t.Fatalf("eur = %d, system_eur = %d", e.balance(t, "eur"), e.balance(t, "system_eur"))
	}
}

func TestFund_RerunningASeedReplays(t *testing.T) {
	e := newEnv(t)
	first, err := e.svc.Fund(context.Background(), "seed-b", "b", 250)
	if err != nil {
		t.Fatal(err)
	}
	second, err := e.svc.Fund(context.Background(), "seed-b", "b", 250)
	if err != nil {
		t.Fatal(err)
	}
	assertReplay(t, first, second)
	if e.balance(t, "b") != 250 {
		t.Fatalf("b = %d after a re-run, want 250", e.balance(t, "b"))
	}
}

func TestFund_Errors(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if _, err := e.svc.Fund(ctx, "k1", "ghost", 10); !errors.Is(err, domain.ErrWalletNotFound) {
		t.Fatalf("unknown wallet: error = %v", err)
	}
	if _, err := e.svc.CreateWallet(ctx, "inr_1", domain.WalletKindUser, "INR"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Fund(ctx, "k2", "inr_1", 10); !errors.Is(err, domain.ErrWalletNotFound) {
		t.Fatalf("no SYSTEM wallet for INR: error = %v", err)
	}
	var ve *domain.ValidationError
	if _, err := e.svc.Fund(ctx, "k3", "b", 0); !errors.As(err, &ve) {
		t.Fatalf("zero amount: error = %v", err)
	}
}

func TestCreateWallet_RejectsInvalidInput(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if _, err := e.svc.CreateWallet(ctx, "bad id", domain.WalletKindUser, "USD"); err == nil {
		t.Fatal("invalid id accepted")
	}
	if _, err := e.svc.CreateWallet(ctx, "c", domain.WalletKindUser, "usd"); err == nil {
		t.Fatal("invalid currency accepted")
	}
	if _, err := e.svc.CreateWallet(ctx, "c", "ADMIN", "USD"); err == nil {
		t.Fatal("invalid kind accepted")
	}
}

// A public request that copies a funding request exactly (same key, the
// SYSTEM wallet as source, the same amount and metadata) matches the
// stored fingerprint. It must still get 403, not a replay of the internal
// funding response.
func TestCreateTransfer_DoesNotReplayAFundingRecord(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if _, err := e.svc.Fund(ctx, "seed-b", "b", 250); err != nil {
		t.Fatal(err)
	}
	_, err := e.svc.CreateTransfer(ctx, domain.TransferRequest{
		IdempotencyKey: "seed-b",
		FromWalletID:   "system_usd",
		ToWalletID:     "b",
		Amount:         250,
		Metadata:       map[string]string{"purpose": "funding"},
	})
	if !errors.Is(err, domain.ErrSystemWalletForbidden) {
		t.Fatalf("error = %v, want ErrSystemWalletForbidden", err)
	}
	if e.balance(t, "b") != 250 {
		t.Fatalf("b = %d, want 250", e.balance(t, "b"))
	}
}
