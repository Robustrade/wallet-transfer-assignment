package repository

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type PostgresStore struct {
	pool *pgxpool.Pool
}

func NewPostgresStore(pool *pgxpool.Pool) *PostgresStore {
	return &PostgresStore{pool: pool}
}

func (s *PostgresStore) Begin(ctx context.Context) (pgx.Tx, error) {
	return s.pool.Begin(ctx)
}

// ClaimIdempotency atomically claims a key. A concurrent request with the same
// key waits for the first transaction, then observes the unique-key conflict.
func (s *PostgresStore) ClaimIdempotency(ctx context.Context, tx pgx.Tx, key, requestHash string) (bool, error) {
	tag, err := tx.Exec(ctx, `
		INSERT INTO idempotency_records (idempotency_key, request_hash)
		VALUES ($1, $2)
		ON CONFLICT (idempotency_key) DO NOTHING
	`, key, requestHash)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

type IdempotencyRecord struct {
	RequestHash string
	Response    []byte
	HTTPStatus  int
}

func (s *PostgresStore) GetIdempotency(ctx context.Context, tx pgx.Tx, key string) (IdempotencyRecord, error) {
	var record IdempotencyRecord
	err := tx.QueryRow(ctx, `
		SELECT request_hash, response_json, http_status
		FROM idempotency_records
		WHERE idempotency_key = $1
	`, key).Scan(&record.RequestHash, &record.Response, &record.HTTPStatus)
	return record, err
}

func (s *PostgresStore) SaveIdempotency(ctx context.Context, tx pgx.Tx, key string, response any, status int) error {
	body, err := json.Marshal(response)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `
		UPDATE idempotency_records
		SET response_json = $2::jsonb, http_status = $3
		WHERE idempotency_key = $1
	`, key, body, status)
	return err
}

// LockWallets locks both rows in a deterministic order to reduce deadlocks.
// The query returns whichever wallets exist; the service checks both IDs.
func (s *PostgresStore) LockWallets(ctx context.Context, tx pgx.Tx, firstID, secondID string) (map[string]int64, error) {
	rows, err := tx.Query(ctx, `
		SELECT wallet_id, balance
		FROM wallets
		WHERE wallet_id IN ($1, $2)
		ORDER BY wallet_id
		FOR UPDATE
	`, firstID, secondID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	balances := make(map[string]int64, 2)
	for rows.Next() {
		var id string
		var balance int64
		if err := rows.Scan(&id, &balance); err != nil {
			return nil, err
		}
		balances[id] = balance
	}
	return balances, rows.Err()
}

func (s *PostgresStore) CreateTransfer(ctx context.Context, tx pgx.Tx, fromID, toID string, amount int64) (int64, error) {
	var id int64
	err := tx.QueryRow(ctx, `
		INSERT INTO transfers (from_wallet_id, to_wallet_id, amount, status)
		VALUES ($1, $2, $3, 'PENDING')
		RETURNING transfer_id
	`, fromID, toID, amount).Scan(&id)
	return id, err
}

func (s *PostgresStore) UpdateWalletBalance(ctx context.Context, tx pgx.Tx, walletID string, delta int64) error {
	_, err := tx.Exec(ctx, `
		UPDATE wallets SET balance = balance + $2, updated_at = NOW()
		WHERE wallet_id = $1
	`, walletID, delta)
	return err
}

func (s *PostgresStore) AddLedgerEntry(ctx context.Context, tx pgx.Tx, transferID int64, walletID, entryType string, amount int64) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO ledger_entries (transfer_id, wallet_id, entry_type, amount)
		VALUES ($1, $2, $3, $4)
	`, transferID, walletID, entryType, amount)
	return err
}

func (s *PostgresStore) SetTransferStatus(ctx context.Context, tx pgx.Tx, transferID int64, status string) error {
	_, err := tx.Exec(ctx, `
		UPDATE transfers SET status = $2, updated_at = NOW()
		WHERE transfer_id = $1
	`, transferID, status)
	return err
}
