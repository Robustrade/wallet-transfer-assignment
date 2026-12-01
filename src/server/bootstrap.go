package server

import (
	"os"
	"os/signal"
	"syscall"

	db "wallet-transfer-assignment/db/generated"
	"wallet-transfer-assignment/internal/handlers"
	"wallet-transfer-assignment/internal/middlewares"
	"wallet-transfer-assignment/internal/repo"
	"wallet-transfer-assignment/internal/usecase"

	"github.com/gofiber/fiber/v3"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog/log"
)

func SetupHandlers(DB *pgxpool.Pool) handlers.RouterMap {
	dbstore := db.NewStore(DB)
	walletRepo := repo.NewWalletRepository(dbstore)
	walletsvc := usecase.NewWalletService(walletRepo)
	transferRepo := repo.NewTransferRepository(dbstore)
	ledgerRepo := repo.NewLedgerEntryRepository(dbstore)
	transfersvc := usecase.NewTransferService(transferRepo, walletRepo, ledgerRepo, dbstore)
	transferHandler := handlers.NewTransferHandler(transfersvc)
	walletHandler := handlers.NewWalletHandler(walletsvc)
	healthHandler := &handlers.HealthCheck{}
	routerMap := handlers.RouterMap{
		"/health":    healthHandler,
		"/wallet/":   walletHandler,
		"/transfer/": transferHandler,
	}
	return routerMap
}

func BootStrap(DB *pgxpool.Pool) *fiber.App {
	app := NewFiberApp()
	middlewares.SetupMiddlewares(app)
	v1 := app.Group("/api/v1/")
	app.Hooks().OnPostShutdown(func(error) error {
		DB.Close()
		return nil
	})
	rMap := SetupHandlers(DB)
	for path, apiFunction := range rMap {
		apigroup := v1.Group(path)
		apiFunction.RegisterRoutes(apigroup)
	}
	return app
}

func StartServer(app *fiber.App, port string) <-chan os.Signal {
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, os.Interrupt, syscall.SIGINT, syscall.SIGTERM)

	go func() {
		err := app.Listen(port, //+strconv.Itoa(s.Config.Port),
			fiber.ListenConfig{
				GracefulContext: nil, // TODO: Implement graceful shutdown.
				EnablePrefork:   false,
			})
		if err != nil {
			log.Fatal().Err(err).Msg("failed to listen")
		}
	}()
	return quit
}
