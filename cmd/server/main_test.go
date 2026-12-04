package main

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"
)

func TestStartupRejectsInvalidConfiguration(t *testing.T) {
	for _, tc := range []struct{ name, url, address, want string }{
		{"missing database", "", "", "DATABASE_URL is required"},
		{"invalid address", "postgres://localhost/wallet", "missing-port", "HTTP_ADDR must be host:port"},
		{"invalid database", "postgres://%zz/wallet", "127.0.0.1:8080", "invalid DATABASE_URL"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("DATABASE_URL", tc.url)
			t.Setenv("HTTP_ADDR", tc.address)
			err := run(context.Background(), slog.New(slog.NewTextHandler(io.Discard, nil)))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v want %q", err, tc.want)
			}
		})
	}
}
