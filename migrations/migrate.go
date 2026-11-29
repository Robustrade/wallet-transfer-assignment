package migrations

import (
	"bytes"
	"context"
	"crypto/sha256"
	"embed"
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed *.sql
var migrationFiles embed.FS

const migrationLockKey int64 = 0x57544d4752415445

type migration struct {
	version  int64
	name     string
	sql      []byte
	checksum []byte
}

type appliedMigration struct {
	name     string
	checksum []byte
}

func Apply(ctx context.Context, pool *pgxpool.Pool) error {
	pending, err := loadMigrations()
	if err != nil {
		return err
	}

	tx, err := pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin migration transaction: %w", err)
	}
	defer func() {
		_ = tx.Rollback(context.Background())
	}()

	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, migrationLockKey); err != nil {
		return fmt.Errorf("lock migration runner: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version BIGINT PRIMARY KEY CHECK (version > 0),
			name TEXT NOT NULL UNIQUE,
			checksum BYTEA NOT NULL CHECK (octet_length(checksum) = 32),
			applied_at TIMESTAMPTZ NOT NULL DEFAULT now()
		)
	`); err != nil {
		return fmt.Errorf("create migration tracking table: %w", err)
	}

	applied, err := readAppliedMigrations(ctx, tx)
	if err != nil {
		return err
	}

	available := make(map[int64]migration, len(pending))
	for _, current := range pending {
		available[current.version] = current
		if previous, ok := applied[current.version]; ok {
			if previous.name != current.name || !bytes.Equal(previous.checksum, current.checksum) {
				return fmt.Errorf("applied migration %d (%s) does not match the embedded migration", current.version, previous.name)
			}
			continue
		}

		if _, err := tx.Exec(ctx, string(current.sql)); err != nil {
			return fmt.Errorf("apply migration %s: %w", current.name, err)
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO schema_migrations (version, name, checksum)
			VALUES ($1, $2, $3)
		`, current.version, current.name, current.checksum); err != nil {
			return fmt.Errorf("record migration %s: %w", current.name, err)
		}
	}

	for version, previous := range applied {
		if _, ok := available[version]; !ok {
			return fmt.Errorf("database has migration %d (%s) that is not present in this build", version, previous.name)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit migrations: %w", err)
	}
	return nil
}

func loadMigrations() ([]migration, error) {
	entries, err := fs.ReadDir(migrationFiles, ".")
	if err != nil {
		return nil, fmt.Errorf("read embedded migrations: %w", err)
	}

	result := make([]migration, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}

		version, err := migrationVersion(entry.Name())
		if err != nil {
			return nil, err
		}
		sql, err := migrationFiles.ReadFile(path.Join(".", entry.Name()))
		if err != nil {
			return nil, fmt.Errorf("read migration %s: %w", entry.Name(), err)
		}
		checksum := sha256.Sum256(sql)
		result = append(result, migration{
			version:  version,
			name:     entry.Name(),
			sql:      sql,
			checksum: checksum[:],
		})
	}

	sort.Slice(result, func(i, j int) bool {
		return result[i].version < result[j].version
	})
	if len(result) == 0 {
		return nil, fmt.Errorf("no SQL migrations found")
	}
	for i := 1; i < len(result); i++ {
		if result[i-1].version == result[i].version {
			return nil, fmt.Errorf("duplicate migration version %d", result[i].version)
		}
	}
	return result, nil
}

func migrationVersion(name string) (int64, error) {
	base := strings.TrimSuffix(name, ".sql")
	parts := strings.SplitN(base, "_", 2)
	if len(parts) != 2 || len(parts[0]) != 6 || parts[1] == "" {
		return 0, fmt.Errorf("invalid migration filename %q; expected NNNNNN_name.sql", name)
	}

	version, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || version < 1 {
		return 0, fmt.Errorf("invalid migration version in filename %q", name)
	}
	return version, nil
}

func readAppliedMigrations(ctx context.Context, tx pgx.Tx) (map[int64]appliedMigration, error) {
	rows, err := tx.Query(ctx, `SELECT version, name, checksum FROM schema_migrations ORDER BY version`)
	if err != nil {
		return nil, fmt.Errorf("read migration history: %w", err)
	}
	defer rows.Close()

	applied := make(map[int64]appliedMigration)
	for rows.Next() {
		var version int64
		var record appliedMigration
		if err := rows.Scan(&version, &record.name, &record.checksum); err != nil {
			return nil, fmt.Errorf("scan migration history: %w", err)
		}
		applied[version] = record
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate migration history: %w", err)
	}
	return applied, nil
}
