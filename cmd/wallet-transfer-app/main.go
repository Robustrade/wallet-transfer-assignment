package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"wallet-transfer-app/version1/internal/config"
	"wallet-transfer-app/version1/internal/database"
	"wallet-transfer-app/version1/internal/router"
	"wallet-transfer-app/version1/internal/wallet/transaction"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cfg, err := config.Load(".env")
	if err != nil {
		log.Fatalf("config: %v", err)
	}

	pool, err := database.NewPostgresPool(ctx, cfg)
	if err != nil {
		log.Fatalf("connect to postgres: %v", err)
	}
	defer pool.Close()

	// Did not want to inject the pool into router then router to next layer,
	// so created a new service layer to handle the business logic and injected the pool into it
	//
	// A request cut off by HTTPWriteTimeout may still complete its transfer: the
	// client retries with the same idempotency key and gets the original result.
	srv := &http.Server{
		Addr:              cfg.ServerAddr,
		Handler:           router.NewRouter(transaction.NewWalletTransfer(pool)),
		ReadHeaderTimeout: cfg.HTTPReadHeaderTimeout,
		ReadTimeout:       cfg.HTTPReadTimeout,
		WriteTimeout:      cfg.HTTPWriteTimeout,
		IdleTimeout:       cfg.HTTPIdleTimeout,
	}

	go func() {
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("server: %v", err)
		}
	}()

	<-ctx.Done()
	log.Println("shutting down")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Printf("shutdown: %v", err)
	}
}
