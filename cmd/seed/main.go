// Command seed creates wallets directly in the database, for local
// testing. It is a separate offline tool, not part of the server, so the
// HTTP API has no way to create money.
//
// Usage: DB_PATH=wallet.db go run ./cmd/seed w1=100 w2=0
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"wallet-transfer-service/internal/db"
	"wallet-transfer-service/internal/repository"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Println("usage: go run ./cmd/seed <walletId>=<balance> ...")
		os.Exit(2)
	}

	dbPath := os.Getenv("DB_PATH")
	if dbPath == "" {
		dbPath = "wallet.db"
	}
	conn, err := db.Open(dbPath)
	if err != nil {
		fmt.Println("failed to open database:", err)
		os.Exit(1)
	}
	defer func() { _ = conn.Close() }()

	failed := false
	for _, arg := range os.Args[1:] {
		id, balanceText, ok := strings.Cut(arg, "=")
		balance, parseErr := strconv.ParseInt(balanceText, 10, 64)
		if !ok || id == "" || parseErr != nil || balance < 0 {
			fmt.Printf("%s: expected <walletId>=<non-negative balance>\n", arg)
			failed = true
			continue
		}

		err := repository.CreateWallet(context.Background(), conn, id, balance)
		switch {
		case errors.Is(err, repository.ErrWalletExists):
			fmt.Printf("%s: already exists, skipped\n", id)
		case err != nil:
			fmt.Printf("%s: %v\n", id, err)
			failed = true
		default:
			fmt.Printf("%s: created with balance %d\n", id, balance)
		}
	}
	if failed {
		os.Exit(1)
	}
}
