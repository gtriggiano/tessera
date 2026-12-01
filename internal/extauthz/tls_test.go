package extauthz

import (
	"crypto/tls"
	"errors"
	"net"
	"os"
	"sync/atomic"
	"testing"
	"time"

	authv3 "github.com/envoyproxy/go-control-plane/envoy/service/auth/v3"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"

	"github.com/gtriggiano/tessera/internal/tlstest"
)

// tlsServer returns a server with TLS, which counts its failed handshakes in
// failed, with the handshake timeout timeout, or the default when zero.
func tlsServer(t *testing.T, failed *atomic.Int32, timeout time.Duration) (*Server, *tlstest.Authority) {
	t.Helper()
	ca := tlstest.NewAuthority(t, "tessera test CA")
	pair := ca.Issue(t, tlstest.Leaf{})
	o := defaultOptions
	o.TLS = &tls.Config{Certificates: []tls.Certificate{pair.Certificate()}}
	o.HandshakeFailed = func() { failed.Add(1) }
	o.HandshakeTimeout = timeout
	return NewServer(allowAll, o), ca
}

// waitCount waits until n reaches want.
func waitCount(t *testing.T, n *atomic.Int32, want int32) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for n.Load() != want {
		if time.Now().After(deadline) {
			t.Fatalf("%d failed handshakes, want %d", n.Load(), want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// waitConns waits until s holds n open connections.
func waitConns(t *testing.T, s *Server, n int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		s.mu.Lock()
		open := len(s.conns)
		s.mu.Unlock()
		if open == n {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d open connections, want %d", open, n)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// A server with TLS answers TLS clients, and counts the handshakes that
// fail: not those of a connection whose client sent nothing, nor those that
// a stop cuts short.
func TestTLSHandshakes(t *testing.T) {
	var failed atomic.Int32
	s, ca := tlsServer(t, &failed, 0)
	address := start(t, s)
	conn, err := grpc.NewClient(address, grpc.WithTransportCredentials(credentials.NewTLS(&tls.Config{RootCAs: ca.Pool(), ServerName: "localhost"})))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := check(t, conn, &authv3.CheckRequest{}); err != nil {
		t.Fatalf("a TLS client: %v", err)
	}

	// A client that closes without sending anything: once the server has
	// closed it, a failure that counts follows, and the count is 1.
	silent, err := net.Dial("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	waitConns(t, s, 2)
	_ = silent.Close()
	waitConns(t, s, 1)
	plain, err := net.Dial("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	defer plain.Close()
	if _, err := plain.Write([]byte("PRI * HTTP/2.0\r\n\r\nSM\r\n\r\n")); err != nil {
		t.Fatal(err)
	}
	waitCount(t, &failed, 1)

	// A client in its handshake when the server stops.
	stuck, err := net.Dial("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	defer stuck.Close()
	if _, err := stuck.Write([]byte{22, 3, 1}); err != nil {
		t.Fatal(err)
	}
	waitConns(t, s, 2)
	// Stop returns once every handshake has.
	s.Stop()
	if got := failed.Load(); got != 1 {
		t.Fatalf("%d failed handshakes, want 1", got)
	}
}

// A client that starts its TLS handshake and does not complete it within the
// handshake timeout counts once, when the server closes its connection.
func TestTLSHandshakeTimeout(t *testing.T) {
	var failed atomic.Int32
	s, _ := tlsServer(t, &failed, 200*time.Millisecond)
	address := start(t, s)
	c, err := net.Dial("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	// The header of a record of the TLS handshake, without the record.
	if _, err := c.Write([]byte{22, 3, 1}); err != nil {
		t.Fatal(err)
	}
	_ = c.SetReadDeadline(time.Now().Add(10 * time.Second))
	if _, err := c.Read(make([]byte, 1)); err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("the server did not close the connection at the handshake timeout: %v", err)
	}
	waitCount(t, &failed, 1)
	// Stop returns once every handshake has: no other count follows.
	s.Stop()
	if got := failed.Load(); got != 1 {
		t.Fatalf("%d failed handshakes, want 1", got)
	}
}
