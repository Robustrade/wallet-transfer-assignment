package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/domain"
)

const walletColumns = `id, kind, currency, balance, updated_at`

func scanWallet(row pgx.Row) (*domain.Wallet, error) {
	var w domain.Wallet
	if err := row.Scan(&w.ID, &w.Kind, &w.Currency, &w.Balance, &w.UpdatedAt); err != nil {
		return nil, err
	}
	return &w, nil
}

// CreateWallet inserts a wallet with a zero balance. Money only enters a
// wallet through a ledger transfer.
func (t *Tx) CreateWallet(ctx context.Context, id domain.WalletID, kind domain.WalletKind, currency domain.Currency) (*domain.Wallet, error) {
	w, err := scanWallet(t.tx.QueryRow(ctx,
		`INSERT INTO wallets (id, kind, currency) VALUES ($1, $2, $3) RETURNING `+walletColumns,
		id, kind, currency))
	if err != nil {
		return nil, fmt.Errorf("create wallet %s: %w", id, err)
	}
	return w, nil
}

// LockWalletsForTransfer locks both wallets and returns them as (from, to).
//
// Locks are taken one statement per wallet, lower id first, so that any
// two transfers touching the same pair queue in the same order and cannot
// deadlock. The comparison uses Go string order; it only has to be the same
// for every caller, not match the database collation.
//
// FOR NO KEY UPDATE is the weakest lock that still serializes balance
// changes. Unlike FOR UPDATE it does not conflict with the FOR KEY SHARE
// lock that foreign-key checks take, so inserting a transfer or ledger row
// that references a locked wallet never waits on it (00-research §4.1).
// Callers must lock before inserting any row that references the wallets.
func (t *Tx) LockWalletsForTransfer(ctx context.Context, from, to domain.WalletID) (*domain.Wallet, *domain.Wallet, error) {
	if from == to {
		return nil, nil, domain.ErrSameWallet
	}
	first, second := from, to
	if second < first {
		first, second = second, first
	}
	a, err := t.lockWallet(ctx, first)
	if err != nil {
		return nil, nil, err
	}
	b, err := t.lockWallet(ctx, second)
	if err != nil {
		return nil, nil, err
	}
	if first == from {
		return a, b, nil
	}
	return b, a, nil
}

func (t *Tx) lockWallet(ctx context.Context, id domain.WalletID) (*domain.Wallet, error) {
	w, err := scanWallet(t.tx.QueryRow(ctx,
		`SELECT `+walletColumns+` FROM wallets WHERE id = $1 FOR NO KEY UPDATE`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("%w: %s", domain.ErrWalletNotFound, id)
	}
	if err != nil {
		return nil, fmt.Errorf("lock wallet %s: %w", id, err)
	}
	return w, nil
}

// ErrBalanceDrift means a wallet's stored balance changed between the lock
// and the update. It cannot happen while callers lock first; it exists so a
// missing lock fails loudly instead of losing money.
var ErrBalanceDrift = errors.New("wallet balance changed while locked")

// ApplyBalanceChanges persists balance changes for locked wallets in one
// round trip.
//
// The update is relative (balance + delta) and must land exactly on the
// in-memory balance; otherwise the transaction is aborted with
// ErrBalanceDrift. The database CHECK still rejects a negative user
// balance on its own.
func (t *Tx) ApplyBalanceChanges(ctx context.Context, changes ...domain.BalanceChange) error {
	ids := make([]string, len(changes))
	deltas := make([]int64, len(changes))
	wallets := make([]*domain.Wallet, len(changes))
	for i, c := range changes {
		ids[i] = string(c.Wallet.ID)
		deltas[i] = c.Delta
		wallets[i] = c.Wallet
	}
	rows, err := t.tx.Query(ctx, `
		UPDATE wallets AS w
		   SET balance = w.balance + v.delta, updated_at = now()
		  FROM unnest($1::text[], $2::bigint[]) AS v(id, delta)
		 WHERE w.id = v.id
		RETURNING w.id, w.balance, w.updated_at`, ids, deltas)
	if err != nil {
		return fmt.Errorf("apply balances: %w", err)
	}
	defer rows.Close()

	byID := make(map[domain.WalletID]*domain.Wallet, len(wallets))
	for _, w := range wallets {
		byID[w.ID] = w
	}
	updated := 0
	for rows.Next() {
		var id domain.WalletID
		var balance int64
		w := &domain.Wallet{}
		if err := rows.Scan(&id, &balance, &w.UpdatedAt); err != nil {
			return fmt.Errorf("apply balances: %w", err)
		}
		target := byID[id]
		if target == nil || balance != target.Balance {
			return fmt.Errorf("%w: %s", ErrBalanceDrift, id)
		}
		target.UpdatedAt = w.UpdatedAt
		updated++
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("apply balances: %w", err)
	}
	if updated != len(wallets) {
		return fmt.Errorf("apply balances: updated %d of %d wallets", updated, len(wallets))
	}
	return nil
}

// GetSystemWallet returns the funding wallet for currency.
func (s *Store) GetSystemWallet(ctx context.Context, currency domain.Currency) (*domain.Wallet, error) {
	w, err := scanWallet(s.pool.QueryRow(ctx,
		`SELECT `+walletColumns+` FROM wallets WHERE kind = 'SYSTEM' AND currency = $1`, currency))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("%w: no SYSTEM wallet for %s", domain.ErrWalletNotFound, currency)
	}
	if err != nil {
		return nil, classify(fmt.Errorf("get system wallet %s: %w", currency, err))
	}
	return w, nil
}

// GetWallet reads a wallet without locking it. Plain reads never block
// on, or slow down, a transfer holding the row lock (MVCC).
func (s *Store) GetWallet(ctx context.Context, id domain.WalletID) (*domain.Wallet, error) {
	w, err := scanWallet(s.pool.QueryRow(ctx, `SELECT `+walletColumns+` FROM wallets WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("%w: %s", domain.ErrWalletNotFound, id)
	}
	if err != nil {
		return nil, classify(fmt.Errorf("get wallet %s: %w", id, err))
	}
	return w, nil
}

// GetWallet reads a wallet inside the transaction, without locking it.
// Reading on the transaction's own connection matters: a second pool
// connection per request could starve the pool under load.
func (t *Tx) GetWallet(ctx context.Context, id domain.WalletID) (*domain.Wallet, error) {
	w, err := scanWallet(t.tx.QueryRow(ctx, `SELECT `+walletColumns+` FROM wallets WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("%w: %s", domain.ErrWalletNotFound, id)
	}
	if err != nil {
		return nil, fmt.Errorf("get wallet %s: %w", id, err)
	}
	return w, nil
}
