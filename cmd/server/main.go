package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/shailendra3223/wallet-transfer-assignment/internal/config"
	"github.com/shailendra3223/wallet-transfer-assignment/internal/database"
	"github.com/shailendra3223/wallet-transfer-assignment/internal/handler"
	"github.com/shailendra3223/wallet-transfer-assignment/internal/repository"
	"github.com/shailendra3223/wallet-transfer-assignment/internal/service"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(logger)

	if err := run(); err != nil {
		slog.Error("server stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load configuration: %w", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	startupCtx, cancelStartup := context.WithTimeout(ctx, cfg.Database.ConnectTimeout)
	pool, err := database.NewPool(startupCtx, cfg.Database)
	cancelStartup()
	if err != nil {
		return fmt.Errorf("initialize database pool: %w", err)
	}
	defer pool.Close()

	transferService := service.NewWithTimeout(repository.New(pool), cfg.TransferTimeout)
	transferHandler := handler.NewTransferHandler(transferService, slog.Default())
	mux := http.NewServeMux()
	mux.Handle("/transfers", transferHandler)

	server := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}
	serverErrors := make(chan error, 1)

	go func() {
		slog.Info("starting HTTP server", "address", cfg.HTTPAddr)
		serverErrors <- server.ListenAndServe()
	}()

	select {
	case err := <-serverErrors:
		if !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("serve HTTP: %w", err)
		}
		return nil
	case <-ctx.Done():
		return shutdownHTTPServer(ctx, server, cfg.ShutdownTimeout)
	}
}

func shutdownHTTPServer(ctx context.Context, server *http.Server, timeout time.Duration) error {
	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), timeout)
	defer cancelShutdown()

	if err := server.Shutdown(shutdownCtx); err != nil {
		slog.WarnContext(ctx, "graceful HTTP shutdown failed; forcing server close", "error", err)
		if closeErr := server.Close(); closeErr != nil {
			return errors.Join(
				fmt.Errorf("graceful HTTP shutdown failed: %w", err),
				fmt.Errorf("force-close HTTP server: %w", closeErr),
			)
		}
		return fmt.Errorf("graceful HTTP shutdown failed; HTTP server was force-closed: %w", err)
	}
	return nil
}
