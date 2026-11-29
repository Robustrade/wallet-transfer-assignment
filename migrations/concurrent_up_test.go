package migrations_test

import (
	"context"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/stdlib"

	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/testutil/testdb"
	"github.com/manish-neemnarayan/wallet-transfer-assignment/migrations"
)

// The server (MIGRATE_ON_START) and cmd/seed both migrate, and so would
// two replicas starting together. Concurrent runs on a fresh database must
// all succeed: one applies the migrations and the others wait, then find
// nothing to do.
func TestUp_ConcurrentRunnersDoNotRace(t *testing.T) {
	db := testdb.New(t)
	ctx := context.Background()
	if _, err := db.Exec(ctx, `DROP SCHEMA public CASCADE; CREATE SCHEMA public`); err != nil {
		t.Fatal(err)
	}

	const runners = 8
	start := make(chan struct{})
	errs := make([]error, runners)
	var wg sync.WaitGroup
	for i := range runners {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sqlDB := stdlib.OpenDB(*db.Config().ConnConfig.Copy())
			defer sqlDB.Close()
			<-start
			errs[i] = migrations.Up(ctx, sqlDB)
		}()
	}
	close(start)
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Errorf("runner %d: %v", i, err)
		}
	}
	var n int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM information_schema.tables
	                             WHERE table_schema = 'public' AND table_name = 'ledger_entries'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("schema not applied: %d (%v)", n, err)
	}
}
