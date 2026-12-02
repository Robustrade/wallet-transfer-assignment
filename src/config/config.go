package config

import (
	"strconv"

	"github.com/caarlos0/env/v11"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/rs/zerolog/pkgerrors"
)

// var parsingError = errors.New("Error parsing")

type ServerConfigAPIServer struct {
	Port string `json:"port" validate:"required"`
}

type Config struct {
	AppPort string `env:"APP_PORT"`
	Dsn     string `env:"DB_DSN"`
}

func GetServerConfig() (*Config, error) {
	cfg := Config{}
	err := env.Parse(&cfg)
	if err != nil {
		log.Fatal().Err(err).Msg("could not parse config from environment")
	}
	return &cfg, nil
}

func ConfigureZeroLog() {
	zerolog.TimeFieldFormat = zerolog.TimeFormatUnix
	zerolog.ErrorStackMarshaler = pkgerrors.MarshalStack
	zerolog.CallerMarshalFunc = func(pc uintptr, file string, line int) string {
		short := file
		for i := len(file) - 1; i > 0; i-- {
			if file[i] == '/' {
				short = file[i+1:]
				break
			}
		}
		file = short
		return file + ":" + strconv.Itoa(line)
	}
	log.Logger = log.With().Caller().Logger()
}
