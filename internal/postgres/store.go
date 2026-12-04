package postgres

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sort"

	"github.com/RahulN12/wallet-transfer-assignment/internal/domain"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Store struct{ Pool *pgxpool.Pool }

type Tx struct{ pgx.Tx }

func (s *Store) Begin(ctx context.Context) (*Tx, error) {
	tx, err := s.Pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, "SET LOCAL lock_timeout = '2s'"); err != nil {
		_ = tx.Rollback(ctx)
		return nil, err
	}
	return &Tx{tx}, nil
}

// Claim waits on an uncommitted competing key. At READ COMMITTED the subsequent
// SELECT gets a new snapshot, including the winner's complete response.
func (t *Tx) Claim(ctx context.Context, r domain.Request) (bool, error) {
	tag, err := t.Exec(ctx, `INSERT INTO idempotency_records(key,from_wallet_id,to_wallet_id,amount)
 VALUES($1,$2,$3,$4) ON CONFLICT(key) DO NOTHING`, r.Key, r.From, r.To, r.Amount)
	return tag.RowsAffected() == 1, err
}

func (t *Tx) Existing(ctx context.Context, key string) (domain.Request, domain.Result, error) {
	var r domain.Request
	var result domain.Result
	r.Key = key
	err := t.QueryRow(ctx, `SELECT from_wallet_id,to_wallet_id,amount,response_status,response_body
 FROM idempotency_records WHERE key=$1`, key).Scan(&r.From, &r.To, &r.Amount, &result.Status, &result.Body)
	return r, result, err
}

func (t *Tx) CreateTransfer(ctx context.Context, id string, r domain.Request) error {
	_, err := t.Exec(ctx, `INSERT INTO transfers(id,from_wallet_id,to_wallet_id,amount,status) VALUES($1,$2,$3,$4,'PENDING')`, id, r.From, r.To, r.Amount)
	return err
}

func (t *Tx) LockWallets(ctx context.Context, from, to string) (map[string]int64, error) {
	ids := []string{from, to}
	sort.Strings(ids)
	balances := make(map[string]int64, 2)
	for _, id := range ids {
		var balance int64
		err := t.QueryRow(ctx, "SELECT balance FROM wallets WHERE id=$1 FOR UPDATE", id).Scan(&balance)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		balances[id] = balance
	}
	return balances, nil
}

func (t *Tx) Move(ctx context.Context, id string, r domain.Request) error {
	// The service has checked both balances while holding these row locks.
	for _, v := range []struct {
		id    string
		delta int64
	}{{r.From, -r.Amount}, {r.To, r.Amount}} {
		tag, err := t.Exec(ctx, "UPDATE wallets SET balance=balance+$2 WHERE id=$1", v.id, v.delta)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return fmt.Errorf("wallet update affected %d rows", tag.RowsAffected())
		}
	}
	_, err := t.Exec(ctx, `INSERT INTO ledger_entries(transfer_id,wallet_id,type,amount)
 VALUES($1,$2,'DEBIT',$4),($1,$3,'CREDIT',$4)`, id, r.From, r.To, r.Amount)
	return err
}

func (t *Tx) Finalize(ctx context.Context, id, key, status string, failure *domain.ErrorInfo, result domain.Result) error {
	var code *string
	if failure != nil {
		code = &failure.Code
	}
	tag, err := t.Exec(ctx, "UPDATE transfers SET status=$2,failure_code=$3 WHERE id=$1 AND status='PENDING'", id, status, code)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return errors.New("transfer was not pending")
	}
	tag, err = t.Exec(ctx, `UPDATE idempotency_records SET transfer_id=$2,response_status=$3,response_body=$4
 WHERE key=$1 AND transfer_id IS NULL`, key, id, result.Status, result.Body)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return errors.New("idempotency claim was not pending")
	}
	return nil
}

func Temporary(err error) bool {
	var e *pgconn.PgError
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	if errors.As(err, &e) {
		return e.Code == "40P01" || e.Code == "40001" || e.Code == "55P03" || e.Code == "57014" || e.Code == "53300" || e.Code == "57P01" || e.Code == "57P02" || e.Code == "57P03" || len(e.Code) >= 2 && e.Code[:2] == "08"
	}
	var networkError net.Error
	return errors.As(err, &networkError) || errors.Is(err, pgconn.ErrConnClosed) || pgconn.SafeToRetry(err) || pgconn.Timeout(err)
}
