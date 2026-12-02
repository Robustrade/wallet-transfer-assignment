package main

import (
	"wallet-transfer-assignment/config"
	postgres "wallet-transfer-assignment/db"
	"wallet-transfer-assignment/server"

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
	app := server.BootStrap(pgdb)

	waitforShutdownInterrupt := server.StartServer(app, cfg.AppPort)
	<-waitforShutdownInterrupt
}
