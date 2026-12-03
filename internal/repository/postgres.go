package repository

import (
	"context"
	"errors"
	"fmt"

	"github.com/KavyaPeraka/wallet-transfer-assignment/internal/domain"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrConflict              = errors.New("record already exists")
	ErrIdempotencyIncomplete = errors.New("idempotency record has no response")
	ErrNotFound              = errors.New("record not found")
)

type Store struct {
	pool *pgxpool.Pool
}

func NewStore(pool *pgxpool.Pool) *Store {
	return &Store{pool: pool}
}

func (s *Store) Begin(ctx context.Context) (*Tx, error) {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return nil, fmt.Errorf("begin transaction: %w", err)
	}
	return &Tx{tx: tx}, nil
}

type Tx struct {
	tx pgx.Tx
}

type IdempotencyRecord struct {
	RequestHash    string
	ResponseStatus *int
	ResponseBody   []byte
}

func (t *Tx) ClaimIdempotency(
	ctx context.Context,
	key string,
	requestHash string,
) (IdempotencyRecord, bool, error) {
	tag, err := t.tx.Exec(ctx, `
		INSERT INTO idempotency_records (idempotency_key, request_hash)
		VALUES ($1, $2)
		ON CONFLICT (idempotency_key) DO NOTHING
	`, key, requestHash)
	if err != nil {
		return IdempotencyRecord{}, false, fmt.Errorf("insert idempotency record: %w", err)
	}

	var record IdempotencyRecord
	err = t.tx.QueryRow(ctx, `
		SELECT request_hash, response_status, response_body
		FROM idempotency_records
		WHERE idempotency_key = $1
		FOR UPDATE
	`, key).Scan(&record.RequestHash, &record.ResponseStatus, &record.ResponseBody)
	if err != nil {
		return IdempotencyRecord{}, false, fmt.Errorf("lock idempotency record: %w", err)
	}
	return record, tag.RowsAffected() == 1, nil
}

func (t *Tx) CreateTransfer(ctx context.Context, transfer domain.Transfer) error {
	_, err := t.tx.Exec(ctx, `
		INSERT INTO transfers (
			id, idempotency_key, from_wallet_id, to_wallet_id, amount, status
		) VALUES ($1, $2, $3, $4, $5, $6)
	`, transfer.ID, transfer.IdempotencyKey, transfer.FromWalletID,
		transfer.ToWalletID, transfer.Amount, transfer.Status)
	if err != nil {
		return fmt.Errorf("create transfer: %w", err)
	}
	return nil
}

func (t *Tx) LockWallets(ctx context.Context, walletIDs []string) (map[string]domain.Wallet, error) {
	rows, err := t.tx.Query(ctx, `
		SELECT id, balance
		FROM wallets
		WHERE id = ANY($1)
		ORDER BY id
		FOR UPDATE
	`, walletIDs)
	if err != nil {
		return nil, fmt.Errorf("lock wallets: %w", err)
	}
	defer rows.Close()

	wallets := make(map[string]domain.Wallet, len(walletIDs))
	for rows.Next() {
		var wallet domain.Wallet
		if err := rows.Scan(&wallet.ID, &wallet.Balance); err != nil {
			return nil, fmt.Errorf("scan wallet: %w", err)
		}
		wallets[wallet.ID] = wallet
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read wallets: %w", err)
	}
	return wallets, nil
}

func (t *Tx) ApplyBalances(
	ctx context.Context,
	fromWalletID string,
	toWalletID string,
	amount int64,
) error {
	tag, err := t.tx.Exec(ctx, `
		UPDATE wallets
		SET balance = CASE
			WHEN id = $1 THEN balance - $3
			WHEN id = $2 THEN balance + $3
		END,
		updated_at = now()
		WHERE id IN ($1, $2)
	`, fromWalletID, toWalletID, amount)
	if err != nil {
		return fmt.Errorf("update wallet balances: %w", err)
	}
	if tag.RowsAffected() != 2 {
		return fmt.Errorf("update wallet balances: expected 2 rows, updated %d", tag.RowsAffected())
	}
	return nil
}

func (t *Tx) CreateLedgerEntries(
	ctx context.Context,
	debitID string,
	creditID string,
	transfer domain.Transfer,
) error {
	_, err := t.tx.Exec(ctx, `
		INSERT INTO ledger_entries (id, wallet_id, transfer_id, entry_type, amount)
		VALUES
			($1, $3, $5, 'DEBIT', $6),
			($2, $4, $5, 'CREDIT', $6)
	`, debitID, creditID, transfer.FromWalletID, transfer.ToWalletID,
		transfer.ID, transfer.Amount)
	if err != nil {
		return fmt.Errorf("create ledger entries: %w", err)
	}
	return nil
}

func (t *Tx) UpdateTransfer(ctx context.Context, transfer domain.Transfer) error {
	tag, err := t.tx.Exec(ctx, `
		UPDATE transfers
		SET status = $2, failure_code = NULLIF($3, ''), updated_at = now()
		WHERE id = $1 AND status = 'PENDING'
	`, transfer.ID, transfer.Status, transfer.FailureCode)
	if err != nil {
		return fmt.Errorf("update transfer: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return domain.ErrInvalidTransition
	}
	return nil
}

func (t *Tx) CompleteIdempotency(
	ctx context.Context,
	key string,
	status int,
	body []byte,
) error {
	tag, err := t.tx.Exec(ctx, `
		UPDATE idempotency_records
		SET response_status = $2, response_body = $3, completed_at = now()
		WHERE idempotency_key = $1 AND completed_at IS NULL
	`, key, status, string(body))
	if err != nil {
		return fmt.Errorf("complete idempotency record: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return ErrIdempotencyIncomplete
	}
	return nil
}

func (t *Tx) Commit(ctx context.Context) error {
	if err := t.tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit transaction: %w", err)
	}
	return nil
}

func (t *Tx) Rollback(ctx context.Context) {
	_ = t.tx.Rollback(ctx)
}

func (s *Store) CreateWallet(ctx context.Context, wallet domain.Wallet) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO wallets (id, balance) VALUES ($1, $2)
	`, wallet.ID, wallet.Balance)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return ErrConflict
		}
		return fmt.Errorf("create wallet: %w", err)
	}
	return nil
}

func (s *Store) GetWallet(ctx context.Context, id string) (domain.Wallet, error) {
	var wallet domain.Wallet
	err := s.pool.QueryRow(ctx, `
		SELECT id, balance FROM wallets WHERE id = $1
	`, id).Scan(&wallet.ID, &wallet.Balance)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Wallet{}, ErrNotFound
		}
		return domain.Wallet{}, fmt.Errorf("get wallet: %w", err)
	}
	return wallet, nil
}
