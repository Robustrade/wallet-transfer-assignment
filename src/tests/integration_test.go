//go:build integration

package assignment_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"uuid"

	postgres "wallet-transfer-assignment/db"
	"wallet-transfer-assignment/db/migration"
	"wallet-transfer-assignment/internal/domain"
	"wallet-transfer-assignment/server"

	"github.com/bytedance/sonic"
	embeddedpostgres "github.com/fergusstrange/embedded-postgres/v2"
	"github.com/fergusstrange/embedded-postgres/v2/eptest"
	"github.com/gofiber/fiber/v3"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var (
	app           *fiber.App
	connectionURL string
	logs          *bytes.Buffer
	setupErr      error
	err           error
	pgdb          *pgxpool.Pool
)

func runMain(m *testing.M) (code int) {
	cfg := GetEmbPostgresConfig()
	// start embeddedpostgres
	return eptest.Run(m, func(pg *embeddedpostgres.EmbeddedPostgres) {
		connectionURL = pg.ConnectionURL()
		// setup dbservice
		pgdb, err = postgres.NewDBService(connectionURL).GetDBInstance()
		if err != nil {
			setupErr = fmt.Errorf("pgdb instantiation failed: %w", err)
		}

		// commence migration
		if err := goose.SetDialect("postgres"); err != nil {
			setupErr = fmt.Errorf("failed to set dialect %w", err)
		}
		db := stdlib.OpenDBFromPool(pgdb)
		goose.SetBaseFS(migration.EmbedMigrations)
		if err := goose.Up(db, "."); err != nil {
			setupErr = fmt.Errorf("migrations failed %w", err)
		}

		// bootstarp app
		app = server.BootStrap(pgdb)
	}, cfg)
}

func TestMain(m *testing.M) {
	code := runMain(m)
	if setupErr != nil {
		log.Fatal(setupErr)
	}
	os.Exit(code)
}

func CreateWallet(t *testing.T, openingBalance int64) *domain.Wallet {
	t.Helper()
	resp, raw := do(t, http.MethodPost, "/api/v1/wallet/create", map[string]any{
		"opening_balance": openingBalance,
	})
	require.Equal(t, http.StatusCreated, resp.StatusCode)

	respBody := map[string]json.RawMessage{}
	err := sonic.Unmarshal(raw, &respBody)
	require.NoError(t, err, "response not unmarshalling")
	wallet := domain.Wallet{}
	err = sonic.Unmarshal(respBody["wallet"], &wallet)
	require.NoError(t, err, "response not unmarshalling")
	require.EqualValues(t, wallet.Balance, openingBalance, "wallet balance not matched")
	return &wallet
}

func GetWalletBalance(t *testing.T, walletID uuid.UUID) int64 {
	t.Helper()
	requestPath := fmt.Sprintf("/api/v1/wallet/balance?id=%s", walletID.String())
	resp, raw := do(t, http.MethodGet, requestPath, nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	respBody := struct {
		Balance int64 `json:"balance"`
	}{}
	err := sonic.Unmarshal(raw, &respBody)
	require.NoError(t, err, "response not unmarshalling")
	return respBody.Balance
}

func doTransfer(t *testing.T, fromWalletBal, toWalletBal, amount int64, idempotencyKey string) (*http.Response, json.RawMessage) {
	t.Helper()
	fromWallet := CreateWallet(t, fromWalletBal)
	toWallet := CreateWallet(t, toWalletBal)
	resp, raw := do(t, http.MethodPost, "/api/v1/transfer/do", domain.TransferReq{
		IdempotencyKey: idempotencyKey,
		FromWalletID:   fromWallet.ID,
		ToWalletID:     toWallet.ID,
		Amount:         amount,
	})
	return resp, raw
}

func TestIntegration(t *testing.T) {
	t.Run("Wallet creation", func(st *testing.T) {
		openingBalance := int64(100)
		CreateWallet(st, openingBalance)
	})

	t.Run("Wallet balance", func(st *testing.T) {
		openingBalance := int64(100)
		wallet := CreateWallet(st, openingBalance)
		bal := GetWalletBalance(st, wallet.ID)
		require.EqualValues(st, wallet.Balance, bal, "wallet balance not matched")
	})

	t.Run("Transfer fail - insufficient balance", func(st *testing.T) {
		resp, raw := doTransfer(st, 100, 200, 300, RandStringBytes(20))
		require.Equal(st, http.StatusBadRequest, resp.StatusCode, "request NOT 200")
		respBody := map[string]json.RawMessage{}
		err := sonic.Unmarshal(raw, &respBody)
		require.NoError(st, err, "response not unmarshalling")
		require.Contains(st, string(respBody["msg"]), "insufficient")
	})

	t.Run("Transfer success and idempotency", func(st *testing.T) {
		idempotencyKey := RandStringBytes(20)
		resp, raw := doTransfer(st, 200, 200, 100, idempotencyKey)
		require.Equal(st, http.StatusOK, resp.StatusCode, "request NOT 200")
		transfer := domain.Transfer{}
		err := sonic.Unmarshal(raw, &transfer)
		require.NoError(st, err, "transfer not unmarshalling")
		require.Equal(st, transfer.IdempotencyKey, idempotencyKey)

		// Idempotency check
		resp, raw = doTransfer(st, 200, 200, 100, idempotencyKey)
		require.Equal(st, http.StatusOK, resp.StatusCode, "request NOT 200")
		transferIdem := domain.Transfer{}
		err = sonic.Unmarshal(raw, &transferIdem)
		require.NoError(st, err, "transfer not unmarshalling")
		require.Equal(st, transfer, transferIdem)
	})

	t.Run("Transfer simultaneous", func(st *testing.T) {
		src := CreateWallet(st, 500)
		dst := CreateWallet(st, 0)
		amount := int64(100)

		numRoutines := 10
		var wg sync.WaitGroup
		errCh := make(chan error, numRoutines)

		for range numRoutines {
			wg.Go(func() {
				idempotencyKey := RandStringBytes(20)
				resp, raw := do(t, http.MethodPost, "/api/v1/transfer/do", domain.TransferReq{
					IdempotencyKey: idempotencyKey,
					FromWalletID:   src.ID,
					ToWalletID:     dst.ID,
					Amount:         amount,
				})
				if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusBadRequest {
					errCh <- fmt.Errorf("status code is %v", resp.StatusCode)
				}
				respBody := map[string]json.RawMessage{}
				err := sonic.Unmarshal(raw, &respBody)
				if err != nil {
					errCh <- err
				}
				if !strings.Contains(string(respBody["msg"]), "insufficient") && resp.StatusCode == http.StatusBadRequest {
					errCh <- fmt.Errorf("unexpected error: %+v", respBody)
				}
			})
		}
		wg.Wait()
		close(errCh)
		for err := range errCh {
			t.Errorf("concurrent transfer error: %v", err)
		}
		NoNegativeBalanceCheck(st, src)
		NoNegativeBalanceCheck(st, dst)
		DBConsistency(st)
	})
}

func NoNegativeBalanceCheck(t *testing.T, wallet *domain.Wallet) {
	bal := GetWalletBalance(t, wallet.ID)
	assert.GreaterOrEqualf(t, bal, int64(0), "wallet balance is negative for %+v", wallet.ID)
	t.Logf("wallet bal %d", bal)
}

func DBConsistency(t *testing.T) {
	ctx := context.Background()
	var totalDebit, totalCredit int64
	query := `SELECT COALESCE(sum(amount) FILTER (WHERE transfer_type = 'DEBIT'), 0),
		       COALESCE(sum(amount) FILTER (WHERE transfer_type = 'CREDIT'), 0)
		  		 FROM ledger_entries`
	pgdb.QueryRow(ctx, query).Scan(&totalDebit, &totalCredit)
	t.Logf("debit %d, credit %d", totalDebit, totalCredit)
	query = `SELECT wallet_id, transfer_type, amount FROM ledger_entries`
	rows, _ := pgdb.Query(ctx, query)
	defer rows.Close()
	for rows.Next() {
		val := struct {
			WalletID     uuid.UUID
			TransferType string
			Amount       int64
		}{}
		err := rows.Scan(&val.WalletID, &val.TransferType, &val.Amount)
		if err != nil {
			assert.NoError(t, err, "row scan failed")
		}
		t.Logf("Row: %v\n", val)
	}
	assert.Equal(t, totalCredit, totalDebit, "balance mismatch")
}
