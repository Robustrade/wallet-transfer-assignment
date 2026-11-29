package postgres_test

import (
	"context"
	"errors"
	"io"
	"net"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/repository/postgres"
	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/testutil/testdb"
)

// stallingProxy forwards TCP traffic to Postgres. Once stalled, it drops
// every reply from the server, so the client waits for an answer that
// never comes, as it would on a dead network path.
type stallingProxy struct {
	ln      net.Listener
	target  string
	stalled atomic.Bool

	mu    sync.Mutex
	conns []net.Conn
}

// kill closes every proxied connection, so a client stuck waiting gets an error.
func (p *stallingProxy) kill() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, c := range p.conns {
		_ = c.Close()
	}
}

func newStallingProxy(t *testing.T, target string) *stallingProxy {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &stallingProxy{ln: ln, target: target}
	t.Cleanup(func() { _ = ln.Close() })
	go p.serve()
	return p
}

func (p *stallingProxy) serve() {
	for {
		client, err := p.ln.Accept()
		if err != nil {
			return
		}
		server, err := net.Dial("tcp", p.target)
		if err != nil {
			_ = client.Close()
			continue
		}
		p.mu.Lock()
		p.conns = append(p.conns, client, server)
		p.mu.Unlock()
		go func() { _, _ = io.Copy(server, client); _ = server.Close() }()
		go func() {
			buf := make([]byte, 32<<10)
			for {
				n, err := server.Read(buf)
				if n > 0 && !p.stalled.Load() {
					if _, werr := client.Write(buf[:n]); werr != nil {
						break
					}
				}
				if err != nil {
					break
				}
			}
			_ = client.Close()
		}()
	}
}

// If the connection stalls during rollback, cleanup must give up after its
// own timeout. Otherwise the connection stays checked out forever, which
// also blocks pool.Close during shutdown.
func TestWithinTx_RollbackGivesUpOnAStalledConnection(t *testing.T) {
	db := testdb.New(t)
	cc := db.Config().ConnConfig
	proxy := newStallingProxy(t, net.JoinHostPort(cc.Host, strconv.Itoa(int(cc.Port))))

	cfg := db.Config().Copy()
	host, port, _ := net.SplitHostPort(proxy.ln.Addr().String())
	cfg.ConnConfig.Host = host
	p, _ := strconv.Atoi(port)
	cfg.ConnConfig.Port = uint16(p)
	cfg.MaxConns = 1
	pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	store := postgres.NewStore(pool, postgres.WithRollbackTimeout(200*time.Millisecond))
	boom := errors.New("boom")
	done := make(chan error, 1)
	start := time.Now()
	go func() {
		done <- store.WithinTx(context.Background(), func(ctx context.Context, tx *postgres.Tx) error {
			if err := tx.Exec(ctx, `SELECT 1`); err != nil {
				return err
			}
			proxy.stalled.Store(true) // the ROLLBACK reply will never arrive
			return boom
		})
	}()

	select {
	case err := <-done:
		if !errors.Is(err, boom) {
			t.Fatalf("error = %v, want boom", err)
		}
		if waited := time.Since(start); waited > 3*time.Second {
			t.Fatalf("rollback took %v", waited)
		}
	case <-time.After(10 * time.Second):
		proxy.kill() // unblock the stuck rollback so pool.Close can return
		<-done
		t.Fatal("WithinTx still blocked in rollback after 10s")
	}
	// pgx destroys the broken connection in the background; it must not
	// stay checked out, or pool.Close would wait for it during shutdown.
	deadline := time.Now().Add(5 * time.Second)
	for pool.Stat().AcquiredConns() != 0 {
		if time.Now().After(deadline) {
			t.Fatalf("%d connections still checked out", pool.Stat().AcquiredConns())
		}
		time.Sleep(20 * time.Millisecond)
	}
}
