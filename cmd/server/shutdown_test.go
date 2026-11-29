package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/testutil/wait"
)

// When graceful shutdown runs out of time, requests still in flight must be
// canceled, so their transactions roll back and release their pool
// connections. Otherwise pool.Close, which waits for every checked-out
// connection, keeps the process alive long past SHUTDOWN_TIMEOUT.
func TestShutdown_CancelsRequestsStillRunningAtTheDeadline(t *testing.T) {
	baseCtx, cancelRequests := context.WithCancel(context.Background())
	defer cancelRequests()

	started := make(chan struct{})
	canceled := make(chan struct{})
	srv := &http.Server{
		BaseContext: func(net.Listener) context.Context { return baseCtx },
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			close(started)
			<-r.Context().Done() // a transfer stuck on a lock, say
			close(canceled)
		}),
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve(ln) }()
	go func() {
		req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, "http://"+ln.Addr().String(), nil)
		if resp, err := http.DefaultClient.Do(req); err == nil {
			_ = resp.Body.Close()
		}
	}()
	wait.For(t, started, "the request to reach the handler")

	begin := time.Now()
	err = shutdown(srv, cancelRequests, 100*time.Millisecond)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("shutdown error = %v, want a deadline error", err)
	}
	select {
	case <-canceled:
	case <-time.After(2 * time.Second):
		t.Fatal("the in-flight request was never canceled")
	}
	if took := time.Since(begin); took > 2*time.Second {
		t.Fatalf("shutdown took %v with a 100ms timeout", took)
	}
}
