package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/shailendra3223/wallet-transfer-assignment/internal/config"
	"github.com/shailendra3223/wallet-transfer-assignment/internal/database"
	"github.com/shailendra3223/wallet-transfer-assignment/migrations"
)

func main() {
	if err := run(); err != nil {
		slog.Error("migration failed", "error", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load configuration: %w", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	pool, err := database.NewPool(ctx, cfg.Database)
	if err != nil {
		return fmt.Errorf("initialize database pool: %w", err)
	}
	defer pool.Close()

	if err := migrations.Apply(ctx, pool); err != nil {
		return err
	}
	slog.Info("database migrations applied")
	return nil
}
