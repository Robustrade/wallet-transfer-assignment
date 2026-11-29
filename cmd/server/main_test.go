package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestShutdownHTTPServerForceCloseCancelsActiveRequest(t *testing.T) {
	requestStarted := make(chan struct{})
	requestCanceled := make(chan struct{})
	testServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(requestStarted)
		<-r.Context().Done()
		close(requestCanceled)
	}))
	defer testServer.Close()

	response := make(chan error, 1)
	go func() {
		_, err := http.Get(testServer.URL)
		response <- err
	}()
	select {
	case <-requestStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("request handler did not start")
	}

	err := shutdownHTTPServer(context.Background(), testServer.Config, 50*time.Millisecond)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("shutdownHTTPServer() error = %v, want graceful shutdown deadline error", err)
	}
	select {
	case <-requestCanceled:
	case <-time.After(2 * time.Second):
		t.Fatal("active request context was not canceled by force-close")
	}
	select {
	case <-response:
	case <-time.After(2 * time.Second):
		t.Fatal("active client request did not finish after force-close")
	}
}
