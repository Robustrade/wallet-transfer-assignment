// Package faultproxy puts a TCP proxy between a test and Postgres so the
// test can make the network fail at an exact moment: drop every reply from
// the server (a dead path, as seen by the client), or start dropping right
// after the client sends a given statement, such as COMMIT.
package faultproxy

import (
	"bytes"
	"context"
	"net"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Proxy forwards connections to one Postgres server.
type Proxy struct {
	ln      net.Listener
	target  string
	stalled atomic.Bool

	mu      sync.Mutex
	marker  []byte        // stall once the client sends this; nil when not armed
	fired   chan struct{} // closed when the marker is seen
	conns   []net.Conn
	stopped bool
}

// Start listens on a free local port and forwards to target (host:port).
// The proxy and every connection through it close when the test ends.
func Start(t testing.TB, target string) *Proxy {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &Proxy{ln: ln, target: target}
	t.Cleanup(p.Kill)
	go p.serve()
	return p
}

// Pool returns a pool connected to db's database through a new proxy. The
// proxy is killed before the pool closes at cleanup, so a connection stuck
// waiting for a dropped reply cannot keep pool.Close waiting.
func Pool(t testing.TB, db *pgxpool.Pool, maxConns int32) (*pgxpool.Pool, *Proxy) {
	t.Helper()
	cc := db.Config().ConnConfig
	p := Start(t, net.JoinHostPort(cc.Host, strconv.Itoa(int(cc.Port))))

	cfg := db.Config().Copy()
	host, port, _ := net.SplitHostPort(p.ln.Addr().String())
	cfg.ConnConfig.Host = host
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.Port = uint16(n)
	cfg.MaxConns = maxConns
	pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		p.Kill()
		pool.Close()
	})
	return pool, p
}

// Stall drops every server reply from now on.
func (p *Proxy) Stall() { p.stalled.Store(true) }

// StallAfterClientSends arms the proxy: once the client sends a packet
// containing marker (matched case-insensitively), that packet still
// reaches the server, but every reply from then on is dropped. With marker
// "commit" the server commits and the client never learns it did. The
// returned channel closes when the marker has been seen.
func (p *Proxy) StallAfterClientSends(marker string) <-chan struct{} {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.marker = bytes.ToLower([]byte(marker))
	p.fired = make(chan struct{})
	return p.fired
}

// Kill closes the listener and every proxied connection, so a client stuck
// waiting for a reply gets an error.
func (p *Proxy) Kill() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.stopped {
		p.stopped = true
		_ = p.ln.Close()
	}
	for _, c := range p.conns {
		_ = c.Close()
	}
}

func (p *Proxy) serve() {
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
		if p.stopped { // Kill ran while this connection was being set up
			p.mu.Unlock()
			_ = client.Close()
			_ = server.Close()
			return
		}
		p.conns = append(p.conns, client, server)
		p.mu.Unlock()
		go p.clientToServer(client, server)
		go p.serverToClient(server, client)
	}
}

func (p *Proxy) clientToServer(client, server net.Conn) {
	defer server.Close()
	buf := make([]byte, 32<<10)
	for {
		n, err := client.Read(buf)
		if n > 0 {
			// Stall before forwarding: once the packet is written the server
			// may answer at once, and that reply must already be dropped.
			p.mu.Lock()
			if p.marker != nil && bytes.Contains(bytes.ToLower(buf[:n]), p.marker) {
				p.stalled.Store(true)
				p.marker = nil
				close(p.fired)
			}
			p.mu.Unlock()
			if _, werr := server.Write(buf[:n]); werr != nil {
				return
			}
		}
		if err != nil {
			return
		}
	}
}

func (p *Proxy) serverToClient(server, client net.Conn) {
	defer client.Close()
	buf := make([]byte, 32<<10)
	for {
		n, err := server.Read(buf)
		if n > 0 && !p.stalled.Load() {
			if _, werr := client.Write(buf[:n]); werr != nil {
				return
			}
		}
		if err != nil {
			return
		}
	}
}
