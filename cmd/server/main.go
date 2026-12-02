package main

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"wallet-transfer-service/internal/db"
	"wallet-transfer-service/internal/handler"
)

func main() {
	port := getEnv("PORT", "8080")
	dbPath := getEnv("DB_PATH", "wallet.db")

	conn, err := db.Open(dbPath)
	if err != nil {
		fmt.Println("failed to open database:", err)
		os.Exit(1)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintln(w, "ok")
	})
	mux.HandleFunc("POST /transfers", handler.NewTransferHandler(conn))
	mux.HandleFunc("GET /wallets/{id}", handler.NewGetWalletHandler(conn))

	// wallet creation is an unauthenticated minting operation (it is not
	// part of the transfer API), so it is only mounted when explicitly
	// opted into - e.g. for local testing or seeding a demo database.
	// It is never mounted by default.
	if getEnv("ENABLE_WALLET_SEEDING", "") == "true" {
		mux.HandleFunc("POST /wallets", handler.NewCreateWalletHandler(conn))
	}

	// every request context derives from requestCtx, so on a forced
	// shutdown we can cancel it: in-flight transactions abort and roll
	// back, which releases their connections and lets conn.Close return.
	requestCtx, cancelRequests := context.WithCancel(context.Background())
	defer cancelRequests()

	srv := &http.Server{
		Addr:        ":" + port,
		Handler:     mux,
		BaseContext: func(net.Listener) context.Context { return requestCtx },
	}

	// run server in background so we can wait for shutdown signal here
	go func() {
		fmt.Println("server starting on :" + port)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			fmt.Println("server error:", err)
			os.Exit(1)
		}
	}()

	// wait for interrupt or terminate signal
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	<-stop

	fmt.Println("shutdown signal received, finishing in-flight requests...")

	// give active requests up to 15s to finish before forcing shutdown
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	if err := srv.Shutdown(ctx); err != nil {
		fmt.Println("graceful shutdown timed out, forcing:", err)
		cancelRequests()
		_ = srv.Close()
	} else {
		fmt.Println("server stopped cleanly")
	}

	// only close the database after in-flight requests have finished
	// (or been cancelled above), so a transfer mid-transaction never
	// loses its connection and Close can't block forever
	_ = conn.Close()
}

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
