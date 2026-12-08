package main

import (
	"wallet-transfer-assignment/config"
	postgres "wallet-transfer-assignment/db"
	"wallet-transfer-assignment/db/migration"
	"wallet-transfer-assignment/server"

	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/rs/zerolog/log"
)

func main() {
	config.ConfigureZeroLog()
	cfg, err := config.GetServerConfig()
	if err != nil {
		log.Fatal().Err(err).Msg("Server configuration retrieval fail.")
	}
	pgdb, err := postgres.NewDBService(cfg.Dsn).GetDBInstance()
	if err != nil {
		log.Fatal().Err(err).Msg("DB instantiation failed")
	}
	if err := goose.SetDialect("postgres"); err != nil {
		log.Fatal().Err(err).Msg("migration commencement failed")
	}
	db := stdlib.OpenDBFromPool(pgdb)
	goose.SetBaseFS(migration.EmbedMigrations)
	if err := goose.Up(db, "."); err != nil {
		log.Fatal().Err(err).Msg("migration failed")
	}
	app := server.BootStrap(pgdb)

	waitforShutdownInterrupt := server.StartServer(app, cfg.AppPort)
	<-waitforShutdownInterrupt
}
