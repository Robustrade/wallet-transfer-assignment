// Command seed creates demo wallets and funds them from the SYSTEM wallets.
//
// It is safe to run repeatedly: existing wallets are kept, and funding uses
// fixed idempotency keys, so a re-run replays instead of minting money twice.
package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/jackc/pgx/v5/stdlib" // database/sql driver "pgx" for migrations

	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/domain"
	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/repository/postgres"
	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/service"
	"github.com/manish-neemnarayan/wallet-transfer-assignment/migrations"
)

type seedWallet struct {
	id       domain.WalletID
	kind     domain.WalletKind
	currency domain.Currency
	fund     int64 // minor units; 0 for none
}

var wallets = []seedWallet{
	{"system_usd", domain.WalletKindSystem, "USD", 0},
	{"system_eur", domain.WalletKindSystem, "EUR", 0},
	{"wallet_1", domain.WalletKindUser, "USD", 1000_00},
	{"wallet_2", domain.WalletKindUser, "USD", 500_00},
	{"wallet_3", domain.WalletKindUser, "USD", 0},
	{"wallet_eur", domain.WalletKindUser, "EUR", 1000_00},
}

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := run(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "seed:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		return errors.New("DATABASE_URL is required")
	}
	db, err := sql.Open("pgx", url)
	if err != nil {
		return err
	}
	err = migrations.Up(ctx, db)
	_ = db.Close()
	if err != nil {
		return err
	}

	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		return err
	}
	defer pool.Close()
	store := postgres.NewStore(pool)
	svc := service.NewTransferService(postgres.ServiceStore{Store: store})

	for _, w := range wallets {
		_, err := store.GetWallet(ctx, w.id)
		switch {
		case errors.Is(err, domain.ErrWalletNotFound):
			if _, err := svc.CreateWallet(ctx, w.id, w.kind, w.currency); err != nil {
				return err
			}
			fmt.Printf("created %-11s %s %s\n", w.id, w.kind, w.currency)
		case err != nil:
			return err
		}
		if w.fund > 0 {
			res, err := svc.Fund(ctx, "seed-"+string(w.id), w.id, w.fund)
			if err != nil {
				return fmt.Errorf("fund %s: %w", w.id, err)
			}
			state := "funded"
			if res.Replayed {
				state = "already funded"
			}
			fmt.Printf("%-14s %-11s %d %s\n", state, w.id, w.fund, w.currency)
		}
	}
	return nil
}
