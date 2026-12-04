package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/RahulN12/wallet-transfer-assignment/internal/httpapi"
	"github.com/RahulN12/wallet-transfer-assignment/internal/postgres"
	"github.com/RahulN12/wallet-transfer-assignment/internal/transfer"
	"github.com/jackc/pgx/v5/pgxpool"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	stopped, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(stopped, logger); err != nil {
		logger.Error("server stopped", "reason", err.Error())
		os.Exit(1)
	}
}

func run(stopped context.Context, logger *slog.Logger) error {
	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		return errors.New("DATABASE_URL is required")
	}
	address := os.Getenv("HTTP_ADDR")
	if address == "" {
		address = "127.0.0.1:8080"
	}
	if _, _, err := net.SplitHostPort(address); err != nil {
		return errors.New("HTTP_ADDR must be host:port")
	}
	config, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return errors.New("invalid DATABASE_URL")
	}
	config.MaxConns = 10
	config.ConnConfig.ConnectTimeout = 5 * time.Second
	config.ConnConfig.RuntimeParams["statement_timeout"] = "10000"
	config.ConnConfig.RuntimeParams["idle_in_transaction_session_timeout"] = "15000"
	startup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	pool, err := pgxpool.NewWithConfig(startup, config)
	if err != nil {
		return errors.New("cannot initialize database pool")
	}
	defer pool.Close()
	if err = pool.Ping(startup); err != nil {
		return errors.New("database is unavailable")
	}
	// Fail startup if the expected schema has not been applied, rather than serving a broken endpoint.
	if _, err = pool.Exec(startup, "SELECT key,response_status,response_body FROM idempotency_records LIMIT 0"); err != nil {
		return errors.New("database schema is unavailable; apply migrations first")
	}
	service := &transfer.Service{Store: &postgres.Store{Pool: pool}}
	server := &http.Server{Addr: address, Handler: httpapi.New(service, logger), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16 << 10}
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return fmt.Errorf("HTTP listener failed: %w", err)
	}
	serverErrors := make(chan error, 1)
	go func() { serverErrors <- server.Serve(listener) }()
	logger.Info("server listening", "address", listener.Addr().String())
	select {
	case err = <-serverErrors:
		if !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("HTTP listener failed: %w", err)
		}
	case <-stopped.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err = server.Shutdown(shutdown); err != nil {
			_ = server.Close()
			return errors.New("graceful shutdown timed out")
		}
	}
	return nil
}
