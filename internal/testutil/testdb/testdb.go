// Package testdb gives each test its own freshly migrated Postgres database.
//
// One container starts per test binary. The schema is migrated once into a
// template database, and every call to New clones it with
// CREATE DATABASE ... TEMPLATE, which takes milliseconds. Tests therefore
// run against real Postgres, stay isolated from each other, and may run in
// parallel.
//
// Without Docker the tests are skipped, unless REQUIRE_DOCKER is set (CI),
// in which case they fail.
package testdb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/docker/docker/client"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/jackc/pgx/v5/stdlib" // database/sql driver "pgx" for goose
	"github.com/testcontainers/testcontainers-go"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"

	"github.com/manish-neemnarayan/wallet-transfer-assignment/migrations"
)

const (
	image        = "postgres:17-alpine"
	templateName = "wallet_template"
	// Concurrency tests open hundreds of connections at once.
	maxServerConnections = "500"
)

var (
	setupOnce sync.Once
	setupErr  error
	baseCfg   *pgxpool.Config // points at the template database
	admin     *pgxpool.Pool   // connected to the "postgres" maintenance database

	createMu sync.Mutex // CREATE DATABASE ... TEMPLATE needs the template to be idle
	dbSeq    atomic.Int64
)

// Option adjusts the pool returned by New.
type Option func(*pgxpool.Config)

// WithMaxConns sets the pool size. Concurrency tests need at least one
// connection per goroutine, or the pool queue serializes them and the test
// proves nothing.
func WithMaxConns(n int32) Option {
	return func(c *pgxpool.Config) { c.MaxConns = n }
}

// WithRuntimeParam sets a session parameter on every connection, for
// example lock_timeout, the way the server configures its pool.
func WithRuntimeParam(name, value string) Option {
	return func(c *pgxpool.Config) { c.ConnConfig.RuntimeParams[name] = value }
}

// New returns a pool connected to a new database that has the full schema
// and no rows. The database is dropped when the test ends.
func New(t testing.TB, opts ...Option) *pgxpool.Pool {
	t.Helper()
	pool, release := Open(t, opts...)
	t.Cleanup(release)
	return pool
}

// Open is New with the cleanup handed to the caller: release closes the
// pool and drops the database. Use it when one test creates many databases
// in a loop, such as a rapid property, so each is released before the
// next instead of all staying open until the test ends.
func Open(t testing.TB, opts ...Option) (pool *pgxpool.Pool, release func()) {
	t.Helper()
	if testing.Short() {
		t.Skip("database test skipped in -short mode")
	}
	setupOnce.Do(setup)
	if setupErr != nil {
		if shouldSkip(setupErr, os.Getenv("REQUIRE_DOCKER") != "") {
			t.Skipf("Docker is not available (set REQUIRE_DOCKER=1 to fail instead): %v", setupErr)
		}
		t.Fatalf("test database setup failed: %v", setupErr)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	name := fmt.Sprintf("test_%d_%d", os.Getpid(), dbSeq.Add(1))
	var err error
	createMu.Lock()
	_, err = admin.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()+" TEMPLATE "+templateName)
	createMu.Unlock()
	if err != nil {
		t.Fatalf("create test database: %v", err)
	}

	cfg := baseCfg.Copy()
	cfg.ConnConfig.Database = name
	cfg.MaxConns = 10
	for _, opt := range opts {
		opt(cfg)
	}
	pool, err = pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("connect to test database: %v", err)
	}

	var once sync.Once
	release = func() {
		once.Do(func() {
			pool.Close()
			dropCtx, dropCancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer dropCancel()
			if _, err := admin.Exec(dropCtx, "DROP DATABASE IF EXISTS "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)"); err != nil {
				t.Logf("drop test database %s: %v", name, err)
			}
		})
	}
	return pool, release
}

// errDockerUnavailable marks the one setup failure that skips the tests.
var errDockerUnavailable = errors.New("docker unavailable")

// shouldSkip reports whether a setup failure skips the database tests.
// Only an unreachable Docker daemon does, and only when REQUIRE_DOCKER is
// unset. Anything else, such as a broken migration, fails the tests.
func shouldSkip(err error, requireDocker bool) bool {
	return errors.Is(err, errDockerUnavailable) && !requireDocker
}

// checkDocker runs probe and reports any failure as errDockerUnavailable.
// testcontainers panics from Docker host discovery when no endpoint
// answers, so a panic here is recovered and reported the same way. Only
// this probe is guarded: container start and migration failures are real
// failures and are never recovered.
func checkDocker(ctx context.Context, probe func(context.Context) error) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("%w: docker host discovery panicked: %v", errDockerUnavailable, r)
		}
	}()
	if err := probe(ctx); err != nil {
		return fmt.Errorf("%w: %w", errDockerUnavailable, err)
	}
	return nil
}

// probeDocker pings the daemon, retrying briefly so that a momentary
// hiccup (several test binaries probing Docker Desktop at once) is not
// mistaken for "no Docker", and then runs testcontainers' own discovery.
// Discovery caches its first result, including a failure, for the whole
// test binary, so it should only run once the daemon has answered.
func probeDocker(ctx context.Context) error {
	cli, err := client.NewClientWithOpts(client.FromEnv, client.WithAPIVersionNegotiation())
	if err != nil {
		return fmt.Errorf("docker client: %w", err)
	}
	defer cli.Close()
	for attempt := 1; ; attempt++ {
		if _, err = cli.Ping(ctx); err == nil {
			break
		}
		if attempt == 5 {
			return fmt.Errorf("docker ping: %w", err)
		}
		time.Sleep(time.Duration(attempt) * 500 * time.Millisecond)
	}
	// Point discovery at the daemon that just answered. Without this it
	// re-derives the host from the Docker context files, which
	// intermittently came back empty when several test binaries started
	// at once, and the whole binary then failed. Only this test process
	// is affected, and an explicit DOCKER_HOST is left alone.
	if os.Getenv("DOCKER_HOST") == "" {
		if err := os.Setenv("DOCKER_HOST", cli.DaemonHost()); err != nil {
			return fmt.Errorf("set DOCKER_HOST: %w", err)
		}
	}

	provider, err := testcontainers.NewDockerProvider()
	if err != nil {
		return err
	}
	defer provider.Close()
	return provider.Health(ctx)
}

func setup() {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	if err := checkDocker(ctx, probeDocker); err != nil {
		setupErr = err
		return
	}

	ctr, err := tcpostgres.Run(ctx, image,
		tcpostgres.WithDatabase(templateName),
		tcpostgres.WithUsername("test"),
		tcpostgres.WithPassword("test"),
		tcpostgres.BasicWaitStrategies(),
		// fsync off is safe for throwaway test data and makes commits cheap.
		testcontainers.WithCmd("postgres", "-c", "fsync=off", "-c", "max_connections="+maxServerConnections),
	)
	if err != nil {
		setupErr = fmt.Errorf("start postgres container: %w", err)
		return
	}
	// The container is removed by the testcontainers reaper when the test
	// binary exits; there is no per-package teardown to forget.

	dsn, err := ctr.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		setupErr = fmt.Errorf("container connection string: %w", err)
		return
	}
	if err := migrateTemplate(ctx, dsn); err != nil {
		setupErr = err
		return
	}

	baseCfg, err = pgxpool.ParseConfig(dsn)
	if err != nil {
		setupErr = fmt.Errorf("parse connection string: %w", err)
		return
	}
	adminCfg := baseCfg.Copy()
	adminCfg.ConnConfig.Database = "postgres"
	adminCfg.MaxConns = 4
	admin, err = pgxpool.NewWithConfig(ctx, adminCfg)
	if err != nil {
		setupErr = fmt.Errorf("connect admin pool: %w", err)
	}
}

func migrateTemplate(ctx context.Context, dsn string) error {
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return fmt.Errorf("open template database: %w", err)
	}
	// Close before cloning: a template with open sessions cannot be copied.
	defer db.Close()
	if err := migrations.Up(ctx, db); err != nil {
		return fmt.Errorf("migrate template database: %w", err)
	}
	return nil
}

// DisableBalanceGuards turns off the triggers that make the database refuse
// a wallet balance that differs from its ledger (migration 00004), on this
// test database only. Negative controls use it to show that the invariant
// checks still see a corrupt ledger when the database lets one through.
func DisableBalanceGuards(t testing.TB, db *pgxpool.Pool) {
	t.Helper()
	for _, s := range []string{
		`ALTER TABLE ledger_entries DISABLE TRIGGER ledger_entries_running_balance`,
		`ALTER TABLE ledger_entries DISABLE TRIGGER ledger_entries_wallet_matches`,
		`ALTER TABLE wallets DISABLE TRIGGER wallets_balance_matches_ledger`,
	} {
		if _, err := db.Exec(context.Background(), s); err != nil {
			t.Fatalf("disable balance guards: %v", err)
		}
	}
}
