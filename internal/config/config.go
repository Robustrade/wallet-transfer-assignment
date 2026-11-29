package config

import (
	"fmt"
	"os"
	"strconv"
	"time"
)

type Config struct {
	HTTPAddr        string
	ShutdownTimeout time.Duration
	TransferTimeout time.Duration
	Database        DatabaseConfig
}

type DatabaseConfig struct {
	Host           string
	Port           int
	Name           string
	User           string
	Password       string
	SSLMode        string
	ConnectTimeout time.Duration
}

func Load() (Config, error) {
	port, err := intFromEnv("DB_PORT", 5432)
	if err != nil {
		return Config{}, err
	}
	if port < 1 || port > 65535 {
		return Config{}, fmt.Errorf("DB_PORT must be between 1 and 65535")
	}

	connectTimeout, err := durationFromEnv("DB_CONNECT_TIMEOUT", 5*time.Second)
	if err != nil {
		return Config{}, err
	}
	shutdownTimeout, err := durationFromEnv("SHUTDOWN_TIMEOUT", 10*time.Second)
	if err != nil {
		return Config{}, err
	}
	transferTimeout, err := durationFromEnv("TRANSFER_TIMEOUT", 10*time.Second)
	if err != nil {
		return Config{}, err
	}

	return Config{
		HTTPAddr:        stringFromEnv("HTTP_ADDR", ":8080"),
		ShutdownTimeout: shutdownTimeout,
		TransferTimeout: transferTimeout,
		Database: DatabaseConfig{
			Host:           stringFromEnv("DB_HOST", "localhost"),
			Port:           port,
			Name:           stringFromEnv("DB_NAME", "wallet_transfer"),
			User:           stringFromEnv("DB_USER", "wallet_app"),
			Password:       os.Getenv("DB_PASSWORD"),
			SSLMode:        stringFromEnv("DB_SSLMODE", "disable"),
			ConnectTimeout: connectTimeout,
		},
	}, nil
}

func stringFromEnv(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}

func intFromEnv(name string, fallback int) (int, error) {
	value := os.Getenv(name)
	if value == "" {
		return fallback, nil
	}

	parsed, err := strconv.Atoi(value)
	if err != nil {
		return 0, fmt.Errorf("%s must be an integer: %w", name, err)
	}
	return parsed, nil
}

func durationFromEnv(name string, fallback time.Duration) (time.Duration, error) {
	value := os.Getenv(name)
	if value == "" {
		return fallback, nil
	}

	parsed, err := time.ParseDuration(value)
	if err != nil {
		return 0, fmt.Errorf("%s must be a valid duration: %w", name, err)
	}
	if parsed <= 0 {
		return 0, fmt.Errorf("%s must be greater than zero", name)
	}
	return parsed, nil
}
