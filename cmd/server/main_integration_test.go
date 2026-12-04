//go:build integration

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type readyLog struct{ ready chan string }

func (h readyLog) Enabled(context.Context, slog.Level) bool { return true }
func (h readyLog) Handle(_ context.Context, r slog.Record) error {
	if r.Message == "server listening" {
		r.Attrs(func(a slog.Attr) bool {
			if a.Key == "address" {
				h.ready <- a.Value.String()
			}
			return true
		})
	}
	return nil
}
func (h readyLog) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h readyLog) WithGroup(string) slog.Handler      { return h }

func TestServerStartupRequestAndGracefulShutdown(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Fatal("TEST_DATABASE_URL is required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	schema := fmt.Sprintf("server_test_%d", time.Now().UnixNano())
	quoted := pgx.Identifier{schema}.Sanitize()
	if _, err = pool.Exec(ctx, "CREATE SCHEMA "+quoted); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_, err := pool.Exec(context.Background(), "DROP SCHEMA "+quoted+" CASCADE")
		if err != nil {
			t.Error(err)
		}
	}()
	u, err := url.Parse(databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	t.Setenv("DATABASE_URL", u.String())
	t.Setenv("HTTP_ADDR", "127.0.0.1:0")
	logger := slog.New(readyLog{ready: make(chan string, 1)})
	if err = run(ctx, logger); err == nil || !strings.Contains(err.Error(), "schema is unavailable") {
		t.Fatalf("missing schema: %v", err)
	}
	conn, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = conn.Exec(ctx, "SET search_path TO "+quoted); err != nil {
		conn.Release()
		t.Fatal(err)
	}
	files, err := filepath.Glob("../../migrations/[0-9]*.sql")
	if err != nil || len(files) == 0 {
		conn.Release()
		t.Fatalf("migration files: %v", err)
	}
	for _, file := range files {
		migration, err := os.ReadFile(file)
		if err != nil {
			conn.Release()
			t.Fatal(err)
		}
		if _, err = conn.Exec(ctx, string(migration)); err != nil {
			conn.Release()
			t.Fatal(err)
		}
	}

	if _, err = conn.Exec(ctx, "INSERT INTO wallets VALUES('a',100,100),('b',0,0)"); err != nil {
		conn.Release()
		t.Fatal(err)
	}
	conn.Release()
	ready := make(chan string, 1)
	serverCtx, stop := context.WithCancel(context.Background())
	defer stop()
	done := make(chan error, 1)
	go func() { done <- run(serverCtx, slog.New(readyLog{ready: ready})) }()
	var address string
	select {
	case address = <-ready:
	case err = <-done:
		t.Fatalf("startup: %v", err)
	case <-ctx.Done():
		t.Fatal("startup timeout")
	}
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Post("http://"+address+"/transfers", "application/json", strings.NewReader(`{"idempotencyKey":"server","fromWalletId":"a","toWalletId":"b","amount":10}`))
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	var result map[string]any
	if err = json.Unmarshal(body, &result); err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 201 || result["status"] != "PROCESSED" {
		t.Fatalf("%d: %s", resp.StatusCode, body)
	}
	stop()
	select {
	case err = <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("shutdown timeout")
	}
}
