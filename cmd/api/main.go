package main

import (
	"log"
	"wallet-transfer-service/internal/config"
	"wallet-transfer-service/internal/database"
	"wallet-transfer-service/internal/handler"
	"wallet-transfer-service/internal/repository"
	"wallet-transfer-service/internal/service"

	"github.com/gin-gonic/gin"
)

func main() {
	cfg := config.Load()

	pool, err := database.NewPostgresPool(cfg.DatabaseURL)
	if err != nil {
		log.Fatalf("connect to PostgreSQL: %v", err)
	}
	defer pool.Close()

	store := repository.NewPostgresStore(pool)
	transferService := service.NewTransferService(store)
	transferHandler := handler.NewTransferHandler(transferService)

	router := gin.Default()
	router.GET("/health", func(c *gin.Context) {
		c.JSON(200, gin.H{"status": "ok"})
	})
	router.POST("/transfers", transferHandler.CreateTransfer)

	log.Printf("wallet transfer API listening on :%s", cfg.AppPort)
	if err := router.Run(":" + cfg.AppPort); err != nil {
		log.Fatal(err)
	}
}
