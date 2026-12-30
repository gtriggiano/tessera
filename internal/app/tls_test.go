package app

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	authv3 "github.com/envoyproxy/go-control-plane/envoy/service/auth/v3"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"

	"github.com/gtriggiano/tessera/internal/config"
	"github.com/gtriggiano/tessera/internal/extauthz"
	"github.com/gtriggiano/tessera/internal/tlstest"
)

// tlsFiles are the files of server.tls of a test, in a directory of their
// own.
type tlsFiles struct {
	cert, key, ca string
	// modified is the modification time of the last version written: each
	// version has its own, an hour before the test, so that no version is
	// racy and a version written in place has another identity.
	modified time.Time
}

func newTLSFiles(t *testing.T) *tlsFiles {
	dir := t.TempDir()
	return &tlsFiles{cert: filepath.Join(dir, "tls.crt"), key: filepath.Join(dir, "tls.key"), ca: filepath.Join(dir, "ca.crt"), modified: time.Now().Add(-time.Hour)}
}

// file writes data to path in place, as a new version.
func (f *tlsFiles) file(t *testing.T, path string, data []byte) {
	t.Helper()
	f.modified = f.modified.Add(time.Second)
	tlstest.WriteFile(t, path, data, f.modified)
}

// write writes the certificate and the key of p in place.
func (f *tlsFiles) write(t *testing.T, p *tlstest.Pair) {
	t.Helper()
	f.file(t, f.cert, p.CertPEM)
	f.file(t, f.key, p.KeyPEM)
}

// rename writes the certificate and the key of p to new files, and renames
// them over the files.
func (f *tlsFiles) rename(t *testing.T, p *tlstest.Pair) {
	t.Helper()
	for _, file := range []struct {
		path string
		data []byte
	}{{f.cert, p.CertPEM}, {f.key, p.KeyPEM}} {
		next := file.path + ".new"
		f.file(t, next, file.data)
		if err := os.Rename(next, file.path); err != nil {
			t.Fatal(err)
		}
	}
}

// server returns the keys of a server block, without its client
// certificate authorities unless clientCAs, followed by extra in the tls
// block.
func (f *tlsFiles) server(clientCAs bool, extra string) string {
	yaml := "  drain_delay: 0s\n  tls:\n    cert_file: " + f.cert + "\n    key_file: " + f.key + "\n"
	if clientCAs {
		yaml += "    client_ca_file: " + f.ca + "\n"
	}
	return yaml + extra
}

// dialTLS opens a client connection to address with the TLS configuration c,
// closed when the test ends.
func dialTLS(t *testing.T, address string, c *tls.Config) *grpc.ClientConn {
	t.Helper()
	target := address
	if socket, ok := strings.CutPrefix(address, config.UnixPrefix); ok {
		target = "unix://" + socket
	}
	conn, err := grpc.NewClient(target, grpc.WithTransportCredentials(credentials.NewTLS(c)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

// served decides a request on conn, which must be allowed, and returns the
// serial number of the certificate of the connection.
func served(t *testing.T, conn *grpc.ClientConn) *big.Int {
	t.Helper()
	return connectionState(t, conn).PeerCertificates[0].SerialNumber
}

// connectionState decides a request on conn, which must be allowed, and
// returns the state of TLS of the connection.
func connectionState(t *testing.T, conn *grpc.ClientConn) tls.ConnectionState {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var p peer.Peer
	resp, err := authv3.NewAuthorizationClient(conn).Check(ctx, &authv3.CheckRequest{}, grpc.Peer(&p))
	if err != nil || codes.Code(resp.GetStatus().GetCode()) != codes.OK {
		t.Fatalf("Check: %v, %v", resp, err)
	}
	info, ok := p.AuthInfo.(credentials.TLSInfo)
	if !ok || len(info.State.PeerCertificates) == 0 {
		t.Fatalf("the connection has no TLS: %v", p.AuthInfo)
	}
	return info.State
}

// newConnection decides a request on a new connection with the TLS
// configuration c, and returns the serial number of its certificate.
func newConnection(t *testing.T, address string, c *tls.Config) *big.Int {
	t.Helper()
	conn := dialTLS(t, address, c)
	defer conn.Close()
	return served(t, conn)
}

// handshakeFails opens one TLS connection to address with the configuration
// c, which offers h2 as gRPC does, and fails the test unless tessera ends it
// in its handshake.
func handshakeFails(t *testing.T, address string, c *tls.Config) {
	t.Helper()
	c = c.Clone()
	c.NextProtos = []string{"h2"}
	conn, err := tls.Dial("tcp", address, c)
	if err != nil {
		return
	}
	defer conn.Close()
	// With TLS 1.3, the client ends its handshake before tessera checks its
	// certificate: tessera's answer comes with the first read.
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	if _, err := conn.Read(make([]byte, 1)); err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("tessera accepted the handshake: %v", err)
	}
}

// cleartext opens a connection to address that starts HTTP/2 without TLS,
// as a gRPC client without TLS does, and waits until tessera closes it.
func cleartext(t *testing.T, address string) {
	t.Helper()
	c, err := net.Dial("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err := c.Write([]byte(clientPreface)); err != nil {
		t.Fatal(err)
	}
	_ = c.SetReadDeadline(time.Now().Add(10 * time.Second))
	for {
		if _, err := c.Read(make([]byte, 512)); err != nil {
			if errors.Is(err, os.ErrDeadlineExceeded) {
				t.Fatal("tessera did not close a connection without TLS")
			}
			return
		}
	}
}

// waitMetric waits until /metrics has line.
func waitMetric(t *testing.T, adminAddress, line string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		_, body := get(t, "http://"+adminAddress+"/metrics")
		if strings.Contains(body, "\n"+line+"\n") {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("no line %s in /metrics:\n%s", line, body)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// hasMetric fails the test unless /metrics has line now.
func hasMetric(t *testing.T, adminAddress, line string) {
	t.Helper()
	if _, body := get(t, "http://"+adminAddress+"/metrics"); !strings.Contains(body, "\n"+line+"\n") {
		t.Fatalf("no line %s in /metrics", line)
	}
}

func notAfterLine(p *tlstest.Pair) string {
	return "tessera_tls_certificate_not_after_timestamp_seconds " + strconv.FormatFloat(float64(p.Leaf.NotAfter.Unix()), 'g', -1, 64)
}

func handshakeErrorsLine(n int) string {
	return "tessera_tls_handshake_errors_total " + strconv.Itoa(n)
}

// certificateEvents returns the certificate_loaded and
// certificate_load_failed events of h, without their duration_ms.
func certificateEvents(h *harness) []string {
	var out []string
	for _, e := range h.events() {
		if strings.Contains(e, " msg=certificate_") {
			e, _, _ = strings.Cut(e, " duration_ms=")
			out = append(out, e)
		}
	}
	return out
}

func loadedEvent(p *tlstest.Pair) string {
	return "level=info msg=certificate_loaded not_after=" + p.Leaf.NotAfter.UTC().Format(time.RFC3339)
}

// A TLS client gets its decisions, a client of TLS 1.2 only too, with the
// default server.tls.min_version; a client without TLS, or without the ALPN
// protocol h2, fails its handshake, and is counted; a connection whose client
// sends nothing is not.
func TestServeTLS(t *testing.T) {
	ca := tlstest.NewAuthority(t, "tessera test CA")
	pair := ca.Issue(t, tlstest.Leaf{})
	f := newTLSFiles(t)
	f.write(t, pair)
	h := launch(t, baseConfig("allow", f.server(false, "")), Options{})
	grpcAddress, adminAddress := h.addresses()
	client := &tls.Config{RootCAs: ca.Pool(), ServerName: "localhost"}
	conn := dialTLS(t, grpcAddress, client)
	if got := served(t, conn); got.Cmp(pair.Leaf.SerialNumber) != 0 {
		t.Fatalf("certificate %v, want %v", got, pair.Leaf.SerialNumber)
	}
	if got := health(t, conn, extauthzService); got.String() != "SERVING" {
		t.Fatalf("health: %v", got)
	}
	hasMetric(t, adminAddress, notAfterLine(pair))
	hasMetric(t, adminAddress, handshakeErrorsLine(0))

	rawConnection(t, grpcAddress, "")
	cleartext(t, grpcAddress)
	waitMetric(t, adminAddress, handshakeErrorsLine(1))
	if got := newConnection(t, grpcAddress, &tls.Config{RootCAs: ca.Pool(), ServerName: "localhost", MaxVersion: tls.VersionTLS12}); got.Cmp(pair.Leaf.SerialNumber) != 0 {
		t.Fatalf("a client of TLS 1.2: certificate %v, want %v", got, pair.Leaf.SerialNumber)
	}
	hasMetric(t, adminAddress, handshakeErrorsLine(1))
	// A client that does not offer h2, which gRPC requires.
	plain, err := tls.Dial("tcp", grpcAddress, client)
	if err == nil {
		_ = plain.SetReadDeadline(time.Now().Add(10 * time.Second))
		_, err = plain.Read(make([]byte, 1))
		_ = plain.Close()
	}
	if err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("a connection without ALPN: %v", err)
	}
	waitMetric(t, adminAddress, handshakeErrorsLine(2))
	// Still served.
	if got := newConnection(t, grpcAddress, client); got.Cmp(pair.Leaf.SerialNumber) != 0 {
		t.Fatalf("certificate %v, want %v", got, pair.Leaf.SerialNumber)
	}
	// A gRPC client without TLS gets no decision. Its retries would count
	// more failed handshakes: no count follows.
	if _, err := check(dialGRPC(t, grpcAddress)); status.Code(err) != codes.Unavailable {
		t.Fatalf("a gRPC client without TLS: %v, want UNAVAILABLE", err)
	}
	if err := h.stop(); err != nil {
		t.Fatal(err)
	}
	events := h.events()
	if len(events) < 3 || !strings.HasPrefix(events[1], loadedEvent(pair)+" duration_ms=") || !strings.HasPrefix(events[2], "level=info msg=listening listener=grpc ") {
		t.Fatalf("events:\n%s", strings.Join(events, "\n"))
	}
}

// server.tls.min_version: "1.2", the default, accepts a client of TLS 1.2
// only, and "1.3" refuses it and counts it; a client that offers TLS 1.3
// gets it with both.
func TestServeTLSMinVersion(t *testing.T) {
	ca := tlstest.NewAuthority(t, "tessera test CA")
	pair := ca.Issue(t, tlstest.Leaf{})
	for _, tc := range []struct {
		name, extra string
		accepted    bool
	}{
		{"default", "", true},
		{"1.2", "    min_version: \"1.2\"\n", true},
		{"1.3", "    min_version: \"1.3\"\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newTLSFiles(t)
			f.write(t, pair)
			h := launch(t, baseConfig("allow", f.server(false, tc.extra)), Options{})
			grpcAddress, adminAddress := h.addresses()
			client := &tls.Config{RootCAs: ca.Pool(), ServerName: "localhost"}
			tls12 := client.Clone()
			tls12.MaxVersion = tls.VersionTLS12
			if tc.accepted {
				if v := connectionState(t, dialTLS(t, grpcAddress, tls12)).Version; v != tls.VersionTLS12 {
					t.Fatalf("a client of TLS 1.2 only: version %x", v)
				}
				hasMetric(t, adminAddress, handshakeErrorsLine(0))
			} else {
				handshakeFails(t, grpcAddress, tls12)
				waitMetric(t, adminAddress, handshakeErrorsLine(1))
			}
			// The minimum is not a maximum: a client that offers TLS 1.3
			// gets it.
			if v := connectionState(t, dialTLS(t, grpcAddress, client)).Version; v != tls.VersionTLS13 {
				t.Fatalf("a client of TLS 1.3: version %x", v)
			}
		})
	}
}

// With server.tls.client_ca_file, a client needs a certificate that one of
// its authorities signs; a new file of authorities applies to the next
// connections.
func TestServeMutualTLS(t *testing.T) {
	ca := tlstest.NewAuthority(t, "tessera test CA")
	clients, others := tlstest.NewAuthority(t, "tessera test client CA"), tlstest.NewAuthority(t, "tessera test other CA")
	pair := ca.Issue(t, tlstest.Leaf{})
	f := newTLSFiles(t)
	f.write(t, pair)
	f.file(t, f.ca, clients.PEM)
	h := launch(t, baseConfig("allow", f.server(true, "")), Options{})
	grpcAddress, adminAddress := h.addresses()
	with := func(p *tlstest.Pair) *tls.Config {
		c := &tls.Config{RootCAs: ca.Pool(), ServerName: "localhost"}
		if p != nil {
			c.Certificates = []tls.Certificate{p.Certificate()}
		}
		return c
	}
	client := clients.Issue(t, tlstest.Leaf{Client: true})
	stranger := others.Issue(t, tlstest.Leaf{Client: true})
	newConnection(t, grpcAddress, with(client))
	hasMetric(t, adminAddress, handshakeErrorsLine(0))
	handshakeFails(t, grpcAddress, with(nil))
	waitMetric(t, adminAddress, handshakeErrorsLine(1))
	handshakeFails(t, grpcAddress, with(stranger))
	waitMetric(t, adminAddress, handshakeErrorsLine(2))
	// With TLS 1.2, the handshake fails for the client too.
	tls12 := with(stranger)
	tls12.MaxVersion = tls.VersionTLS12
	handshakeFails(t, grpcAddress, tls12)
	waitMetric(t, adminAddress, handshakeErrorsLine(3))

	// The other authority replaces the first: the clients swap places.
	f.file(t, f.ca, others.PEM)
	newConnection(t, grpcAddress, with(stranger))
	handshakeFails(t, grpcAddress, with(client))
	waitMetric(t, adminAddress, handshakeErrorsLine(4))
	// Both authorities in one file.
	f.file(t, f.ca, append(append([]byte{}, clients.PEM...), others.PEM...))
	newConnection(t, grpcAddress, with(client))
	newConnection(t, grpcAddress, with(stranger))
	hasMetric(t, adminAddress, handshakeErrorsLine(4))
	wantEvents(t, certificateEvents(h), []string{loadedEvent(pair), loadedEvent(pair), loadedEvent(pair)})
}

// The exit criterion of the TLS of the listener: a certificate replaced in
// its files is used without a restart, by the next connections, whether the
// files are renamed over or rewritten in place; an open connection keeps its
// certificate. Invalid files leave the certificate in use, with one
// certificate_load_failed event for each new failure, and are not read again
// at each connection.
func TestCertificateRotation(t *testing.T) {
	ca := tlstest.NewAuthority(t, "tessera test CA")
	f := newTLSFiles(t)
	first := ca.Issue(t, tlstest.Leaf{})
	f.write(t, first)
	var reads atomic.Int32
	h := launch(t, baseConfig("allow", f.server(false, "")), Options{certificateHooks: certificateHooks{read: func(context.Context) { reads.Add(1) }}})
	grpcAddress, adminAddress := h.addresses()
	client := &tls.Config{RootCAs: ca.Pool(), ServerName: "localhost"}
	open := dialTLS(t, grpcAddress, client)
	want := func(p *tlstest.Pair, n int32) {
		t.Helper()
		if got := newConnection(t, grpcAddress, client); got.Cmp(p.Leaf.SerialNumber) != 0 {
			t.Fatalf("a new connection got the certificate %v, want %v", got, p.Leaf.SerialNumber)
		}
		if got := reads.Load(); got != n {
			t.Fatalf("%d reads of the files, want %d", got, n)
		}
		hasMetric(t, adminAddress, notAfterLine(p))
	}
	if got := served(t, open); got.Cmp(first.Leaf.SerialNumber) != 0 {
		t.Fatalf("certificate %v, want %v", got, first.Leaf.SerialNumber)
	}
	// Unchanged files are not read again.
	want(first, 0)

	second := ca.Issue(t, tlstest.Leaf{NotAfter: time.Now().Add(48 * time.Hour)})
	f.rename(t, second)
	want(second, 1)
	want(second, 1)
	// The open connection keeps its certificate.
	if got := served(t, open); got.Cmp(first.Leaf.SerialNumber) != 0 {
		t.Fatalf("the open connection: certificate %v, want %v", got, first.Leaf.SerialNumber)
	}

	third := ca.Issue(t, tlstest.Leaf{NotAfter: time.Now().Add(72 * time.Hour)})
	f.write(t, third)
	want(third, 2)

	// Invalid content: the certificate in use stays, and the version is
	// not read again.
	f.file(t, f.cert, []byte("not a certificate\n"))
	want(third, 3)
	want(third, 3)
	want(third, 3)

	// A key that does not match the certificate, then the key.
	fourth := ca.Issue(t, tlstest.Leaf{NotAfter: time.Now().Add(96 * time.Hour)})
	f.file(t, f.cert, fourth.CertPEM)
	want(third, 4)
	want(third, 4)
	f.file(t, f.key, fourth.KeyPEM)
	want(fourth, 5)

	// A missing file fails without a read, once.
	if err := os.Remove(f.key); err != nil {
		t.Fatal(err)
	}
	want(fourth, 5)
	want(fourth, 5)
	// Back with the content in use: no new event.
	f.file(t, f.key, fourth.KeyPEM)
	want(fourth, 6)
	want(fourth, 6)
	// The same failure, after a success, is a new failure.
	if err := os.Remove(f.key); err != nil {
		t.Fatal(err)
	}
	want(fourth, 6)

	// The very files in use, back after a failure, end it: the same
	// failure is a new one.
	f.file(t, f.key, fourth.KeyPEM)
	want(fourth, 7)
	link := func(from, to string) {
		t.Helper()
		_ = os.Remove(to)
		if err := os.Link(from, to); err != nil {
			t.Fatal(err)
		}
	}
	link(f.key, f.key+".in-use")
	f.file(t, f.key+".invalid", []byte("not a key\n"))
	link(f.key+".invalid", f.key+".rejected")
	link(f.key+".invalid", f.key)
	want(fourth, 8)
	link(f.key+".in-use", f.key)
	want(fourth, 9)
	want(fourth, 9)
	link(f.key+".rejected", f.key)
	want(fourth, 10)

	hasMetric(t, adminAddress, handshakeErrorsLine(0))
	if err := h.stop(); err != nil {
		t.Fatal(err)
	}
	wantEvents(t, certificateEvents(h), []string{
		loadedEvent(first),
		loadedEvent(second),
		loadedEvent(third),
		`level=warn msg=certificate_load_failed key=server.tls.cert_file error="the file has no PEM certificate"`,
		`level=warn msg=certificate_load_failed key=server.tls.key_file error="the private key does not match the certificate"`,
		loadedEvent(fourth),
		`level=warn msg=certificate_load_failed key=server.tls.key_file error="the file does not exist"`,
		`level=warn msg=certificate_load_failed key=server.tls.key_file error="the file does not exist"`,
		`level=warn msg=certificate_load_failed key=server.tls.key_file error="the file has no PEM private key"`,
		`level=warn msg=certificate_load_failed key=server.tls.key_file error="the file has no PEM private key"`,
	})
}

// A key that changes between the description of the files and their read fails
// the check of a connection once: the next connection, which finds it so, does
// not report the failure again. Another failure, or another version, is
// reported. The valid version described before the read is not taken for the
// one that failed: back in place, it is loaded.
func TestCertificateChangedAfterStat(t *testing.T) {
	ca, clients := tlstest.NewAuthority(t, "tessera test CA"), tlstest.NewAuthority(t, "tessera test client CA")
	first, second := ca.Issue(t, tlstest.Leaf{}), ca.Issue(t, tlstest.Leaf{})
	client := &tls.Config{RootCAs: ca.Pool(), ServerName: "localhost", Certificates: []tls.Certificate{clients.Issue(t, tlstest.Leaf{Client: true}).Certificate()}}
	dir := t.TempDir()
	// change puts something in place of the key described.
	type change struct {
		name    string
		put     func(path string) error
		problem string
	}
	write := func(content string, mode os.FileMode) func(string) error {
		return func(path string) error { return os.WriteFile(path, []byte(content), mode) }
	}
	invalid := change{"invalid", write("not a key\n", 0o644), "the file has no PEM private key"}
	tooLarge := change{"too large", write(strings.Repeat("\n", MaxCertificateFileBytes+1), 0o644), "the file is larger than 1 MiB"}
	for _, tc := range []change{
		invalid,
		tooLarge,
		// The client CA file, which comes after the key, is written again.
		{"too large, and another file", func(path string) error {
			return errors.Join(tooLarge.put(path), os.WriteFile(filepath.Join(filepath.Dir(path), "ca.crt"), clients.PEM, 0o644))
		}, tooLarge.problem},
		{"removed", func(string) error { return nil }, "the file does not exist"},
		{"a directory", func(path string) error { return os.Symlink(dir, path) }, "not a regular file"},
		{"unreadable", write("", 0), "the file cannot be opened: permission denied"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name == "unreadable" && os.Geteuid() <= 0 {
				t.Skip("root, or a platform without users, opens the file")
			}
			f := newTLSFiles(t)
			f.write(t, first)
			f.file(t, f.ca, clients.PEM)
			described := f.key + ".described"
			changes := make(chan change, 1) // of the next read
			h := launch(t, baseConfig("allow", f.server(true, "")), Options{certificateHooks: certificateHooks{read: func(context.Context) {
				select {
				case c := <-changes:
					if err := errors.Join(os.Rename(f.key, described), c.put(f.key)); err != nil {
						t.Error(err)
					}
				default:
				}
			}}})
			grpcAddress, _ := h.addresses()
			serves := func(p *tlstest.Pair) {
				t.Helper()
				if got := newConnection(t, grpcAddress, client); got.Cmp(p.Leaf.SerialNumber) != 0 {
					t.Fatalf("certificate %v, want %v", got, p.Leaf.SerialNumber)
				}
			}
			want := []string{loadedEvent(first)}
			for _, st := range []struct {
				change
				connections int
			}{{invalid, 2}, {tc, 2}, {tc, 1}} {
				f.rename(t, second)
				changes <- st.change
				for range st.connections {
					serves(first)
				}
				want = append(want, `level=warn msg=certificate_load_failed key=server.tls.key_file error="`+st.problem+`"`)
				wantEvents(t, certificateEvents(h), want)
			}
			// The version described, back before another connection.
			if err := os.Rename(described, f.key); err != nil {
				t.Fatal(err)
			}
			serves(second)
			wantEvents(t, certificateEvents(h), append(want, loadedEvent(second)))
		})
	}
}

// testClock is a clock of the tests: base, moved forward by set.
type testClock struct {
	base   time.Time
	offset atomic.Int64
}

func (c *testClock) now() time.Time        { return c.base.Add(time.Duration(c.offset.Load())) }
func (c *testClock) set(d time.Duration)   { c.offset.Store(int64(d)) }
func newTestClock() *testClock             { return &testClock{base: time.Now()} }
func at(d time.Duration, reads int32) step { return step{d, reads} }
func (st step) String() string             { return st.at.String() }

// step is a new connection at a time of a test clock, and the reads of the
// files after it.
type step struct {
	at    time.Duration
	reads int32
}

// A racy version of the files, modified less than 2 seconds before its read,
// is read again at most once a second, until a read starts 2 seconds after
// its modification, without an event. A modification time in the future
// keeps it racy: it is read once a second, as long as connections come.
func TestCertificateRacyVersion(t *testing.T) {
	ca := tlstest.NewAuthority(t, "tessera test CA")
	pair := ca.Issue(t, tlstest.Leaf{})
	for _, tc := range []struct {
		name     string
		modified time.Duration // from the start of the test clock
		steps    []step
	}{
		{"recent", 9 * time.Second, []step{at(10*time.Second, 1), at(10500*time.Millisecond, 1), at(10990*time.Millisecond, 1), at(11*time.Second, 2), at(11500*time.Millisecond, 2), at(12*time.Second, 3), at(13*time.Second, 3), at(time.Minute, 3)}},
		{"future", time.Hour, []step{at(10*time.Second, 1), at(10500*time.Millisecond, 1), at(11*time.Second, 2), at(11500*time.Millisecond, 2), at(12*time.Second, 3), at(13*time.Second, 4), at(time.Minute, 5)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clock := newTestClock()
			f := newTLSFiles(t)
			modified := clock.base.Add(tc.modified)
			tlstest.WriteFile(t, f.cert, pair.CertPEM, modified)
			tlstest.WriteFile(t, f.key, pair.KeyPEM, modified)
			var reads atomic.Int32
			h := launch(t, baseConfig("allow", f.server(false, "")), Options{certificateHooks: certificateHooks{now: clock.now, read: func(context.Context) { reads.Add(1) }}})
			grpcAddress, _ := h.addresses()
			client := &tls.Config{RootCAs: ca.Pool(), ServerName: "localhost"}
			for _, st := range tc.steps {
				clock.set(st.at)
				newConnection(t, grpcAddress, client)
				if got := reads.Load(); got != st.reads {
					t.Fatalf("at %v: %d reads, want %d", st, got, st.reads)
				}
			}
			wantEvents(t, certificateEvents(h), []string{loadedEvent(pair)})
		})
	}
}

// Concurrent connections read a change of the files once: those that arrive
// during the check of the change wait for it, and read nothing.
func TestCertificateReadOnce(t *testing.T) {
	ca := tlstest.NewAuthority(t, "tessera test CA")
	first, second := ca.Issue(t, tlstest.Leaf{}), ca.Issue(t, tlstest.Leaf{})
	f := newTLSFiles(t)
	f.write(t, first)
	var reads atomic.Int32
	entered, release := make(chan struct{}, 1), make(chan struct{})
	const waiting = 16
	waits := make(chan struct{}, waiting)
	h := launch(t, baseConfig("allow", f.server(false, "")), Options{certificateHooks: certificateHooks{
		read: func(context.Context) {
			if reads.Add(1) == 1 {
				entered <- struct{}{}
				<-release
			}
		},
		wait: func() { waits <- struct{}{} },
	}})
	grpcAddress, adminAddress := h.addresses()
	client := &tls.Config{RootCAs: ca.Pool(), ServerName: "localhost"}
	f.rename(t, second)
	results := make(chan error, waiting+1)
	connect := func() {
		conn, err := grpc.NewClient(grpcAddress, grpc.WithTransportCredentials(credentials.NewTLS(client)))
		if err != nil {
			results <- err
			return
		}
		defer conn.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		var p peer.Peer
		if _, err := authv3.NewAuthorizationClient(conn).Check(ctx, &authv3.CheckRequest{}, grpc.Peer(&p)); err != nil {
			results <- err
			return
		}
		if got := p.AuthInfo.(credentials.TLSInfo).State.PeerCertificates[0].SerialNumber; got.Cmp(second.Leaf.SerialNumber) != 0 {
			results <- errors.New("a connection got the replaced certificate")
			return
		}
		results <- nil
	}
	// One connection checks the files, and holds its read; the others wait
	// for it.
	go connect()
	<-entered
	for range waiting {
		go connect()
	}
	for range waiting {
		<-waits
	}
	close(release)
	for range waiting + 1 {
		if err := <-results; err != nil {
			t.Error(err)
		}
	}
	if got := reads.Load(); got != 1 {
		t.Fatalf("%d reads, want 1", got)
	}
	hasMetric(t, adminAddress, handshakeErrorsLine(0))
	wantEvents(t, certificateEvents(h), []string{loadedEvent(first), loadedEvent(second)})
}

// A read of the files longer than its bound fails the check: the connection
// is served with the certificate in use, within the handshake timeout, and
// the failure is reported once. For the next second, connections get the
// certificate in use without a check; then a read that ends in time loads the
// new files. Both timeouts are shortened, in the ratio of serve: 1 s to 5 s.
func TestCertificateReadTimeout(t *testing.T) {
	ca := tlstest.NewAuthority(t, "tessera test CA")
	first, second := ca.Issue(t, tlstest.Leaf{}), ca.Issue(t, tlstest.Leaf{})
	if checkTimeout*5 != extauthz.HandshakeTimeout {
		t.Fatalf("the check timeout %v is not a fifth of the handshake timeout %v: adapt the ratio of this test", checkTimeout, extauthz.HandshakeTimeout)
	}
	f := newTLSFiles(t)
	f.write(t, first)
	clock := newTestClock()
	var slow atomic.Bool
	var reads atomic.Int32
	h := launch(t, baseConfig("allow", f.server(false, "")), Options{
		handshakeTimeout: 500 * time.Millisecond,
		certificateHooks: certificateHooks{
			now:     clock.now,
			timeout: 100 * time.Millisecond,
			read: func(ctx context.Context) {
				reads.Add(1)
				if slow.Load() {
					<-ctx.Done()
				}
			},
		},
	})
	grpcAddress, adminAddress := h.addresses()
	client := &tls.Config{RootCAs: ca.Pool(), ServerName: "localhost"}
	slow.Store(true)
	f.rename(t, second)
	served := func(st step, p *tlstest.Pair) {
		t.Helper()
		clock.set(st.at)
		if got := newConnection(t, grpcAddress, client); got.Cmp(p.Leaf.SerialNumber) != 0 {
			t.Fatalf("at %v: certificate %v, want %v", st, got, p.Leaf.SerialNumber)
		}
		if got := reads.Load(); got != st.reads {
			t.Fatalf("at %v: %d reads, want %d", st, got, st.reads)
		}
	}
	// The read times out; during the back-off, no read.
	served(at(0, 1), first)
	served(at(500*time.Millisecond, 1), first)
	// After it, a read again, which times out again: no new event.
	served(at(time.Second, 2), first)
	hasMetric(t, adminAddress, notAfterLine(first))
	slow.Store(false)
	served(at(2*time.Second, 3), second)
	hasMetric(t, adminAddress, handshakeErrorsLine(0))
	wantEvents(t, certificateEvents(h), []string{
		loadedEvent(first),
		`level=warn msg=certificate_load_failed key=server.tls.cert_file error="reading the file took too long"`,
		loadedEvent(second),
	})
}

// A certificate that has expired, or is not valid yet, is a configuration
// warning, and tessera serves it.
func TestCertificateValidityWarnings(t *testing.T) {
	ca := tlstest.NewAuthority(t, "tessera test CA")
	now := time.Now()
	for _, tc := range []struct {
		name    string
		leaf    tlstest.Leaf
		warning string
	}{
		{"expired", tlstest.Leaf{NotBefore: now.Add(-48 * time.Hour), NotAfter: now.Add(-24 * time.Hour)}, "the certificate has expired"},
		{"not valid yet", tlstest.Leaf{NotBefore: now.Add(24 * time.Hour), NotAfter: now.Add(48 * time.Hour)}, "the certificate is not valid yet"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pair := ca.Issue(t, tc.leaf)
			f := newTLSFiles(t)
			f.write(t, pair)
			h := launch(t, baseConfig("allow", f.server(false, "")), Options{})
			grpcAddress, adminAddress := h.addresses()
			// A client that does not check the certificate gets it.
			if got := newConnection(t, grpcAddress, &tls.Config{InsecureSkipVerify: true}); got.Cmp(pair.Leaf.SerialNumber) != 0 {
				t.Fatalf("certificate %v, want %v", got, pair.Leaf.SerialNumber)
			}
			hasMetric(t, adminAddress, notAfterLine(pair))
			events := h.events()
			if len(events) < 3 || events[1] != `level=warn msg=config_warning key=server.tls.cert_file warning="`+tc.warning+`"` || !strings.HasPrefix(events[2], loadedEvent(pair)+" ") {
				t.Fatalf("events:\n%s", strings.Join(events, "\n"))
			}
		})
	}
}

// A certificate that expires while tessera runs stays in use: tessera goes on
// serving it, without reading its files again, a client that checks its dates
// refuses it, and a connection opened before goes on working.
func TestCertificateExpiresWhileServing(t *testing.T) {
	ca := tlstest.NewAuthority(t, "tessera test CA")
	pair := ca.Issue(t, tlstest.Leaf{NotAfter: time.Now().Add(time.Hour)})
	f := newTLSFiles(t)
	f.write(t, pair)
	clock := newTestClock()
	var reads atomic.Int32
	h := launch(t, baseConfig("allow", f.server(false, "")), Options{certificateHooks: certificateHooks{now: clock.now, read: func(context.Context) { reads.Add(1) }}})
	grpcAddress, adminAddress := h.addresses()
	client := &tls.Config{RootCAs: ca.Pool(), ServerName: "localhost"}
	open := dialTLS(t, grpcAddress, client)
	if got := served(t, open); got.Cmp(pair.Leaf.SerialNumber) != 0 {
		t.Fatalf("certificate %v, want %v", got, pair.Leaf.SerialNumber)
	}

	// Two hours later, for tessera and for its clients. tessera never reads
	// its clock to judge the certificate: the clock of the client,
	// tls.Config.Time, is what makes the certificate expired, as Envoy's
	// does. The clock of tessera only moves past its checks of the files.
	clock.set(2 * time.Hour)
	later := client.Clone()
	later.Time = func() time.Time { return time.Now().Add(2 * time.Hour) }
	handshakeFails(t, grpcAddress, later)
	waitMetric(t, adminAddress, handshakeErrorsLine(1))
	if got := newConnection(t, grpcAddress, &tls.Config{InsecureSkipVerify: true}); got.Cmp(pair.Leaf.SerialNumber) != 0 {
		t.Fatalf("a new connection got the certificate %v, want the expired %v", got, pair.Leaf.SerialNumber)
	}
	if got := served(t, open); got.Cmp(pair.Leaf.SerialNumber) != 0 {
		t.Fatalf("the open connection: certificate %v, want %v", got, pair.Leaf.SerialNumber)
	}
	if got := reads.Load(); got != 0 {
		t.Errorf("%d reads of the files, want 0", got)
	}
	hasMetric(t, adminAddress, notAfterLine(pair))
	if err := h.stop(); err != nil {
		t.Fatal(err)
	}
	wantEvents(t, certificateEvents(h), []string{loadedEvent(pair)})
}

// A Unix socket can have TLS too.
func TestServeTLSOnAUnixSocket(t *testing.T) {
	ca := tlstest.NewAuthority(t, "tessera test CA")
	pair := ca.Issue(t, tlstest.Leaf{})
	f := newTLSFiles(t)
	f.write(t, pair)
	h := launch(t, strings.Replace(baseConfig("allow", f.server(false, "")), grpcPlaceholder, "unix:grpc.sock", 1), Options{})
	grpcAddress, _ := h.addresses()
	if got := newConnection(t, grpcAddress, &tls.Config{RootCAs: ca.Pool(), ServerName: "localhost"}); got.Cmp(pair.Leaf.SerialNumber) != 0 {
		t.Fatalf("certificate %v, want %v", got, pair.Leaf.SerialNumber)
	}
}

// LoadCertificate reads every file of server.tls, in the formats of PEM
// that tessera knows: one that cannot be used is a configuration error at
// its key, without its path or its content.
func TestLoadCertificate(t *testing.T) {
	ca := tlstest.NewAuthority(t, "tessera test CA")
	pair, other := ca.Issue(t, tlstest.Leaf{}), ca.Issue(t, tlstest.Leaf{})
	rsaPair := ca.Issue(t, tlstest.Leaf{RSA: true})
	block := func(typ string, data []byte) []byte { return pem.EncodeToMemory(&pem.Block{Type: typ, Bytes: data}) }
	join := func(parts ...[]byte) []byte { return bytes.Join(parts, nil) }
	sec1, err := x509.MarshalECPrivateKey(pair.Key.(*ecdsa.PrivateKey))
	if err != nil {
		t.Fatal(err)
	}
	x25519, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	x25519PKCS8, err := x509.MarshalPKCS8PrivateKey(x25519)
	if err != nil {
		t.Fatal(err)
	}
	legacy := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Headers: map[string]string{"Proc-Type": "4,ENCRYPTED", "DEK-Info": "AES-128-CBC,00000000000000000000000000000000"}, Bytes: sec1})
	large := join(pair.CertPEM, bytes.Repeat([]byte("# padding\n"), MaxCertificateFileBytes/10))

	// load writes the files that are not nil, a configuration that names
	// them, and loads the certificate. A nil cert or key is a missing file.
	load := func(t *testing.T, cert, key, clientCAs []byte) (*Certificate, string, error) {
		t.Helper()
		dir := t.TempDir()
		yaml := "server:\n  tls:\n    cert_file: tls.crt\n    key_file: tls.key\n"
		for name, data := range map[string][]byte{"tls.crt": cert, "tls.key": key, "ca.crt": clientCAs} {
			if data != nil {
				tlstest.WriteFile(t, filepath.Join(dir, name), data, time.Time{})
			}
		}
		if clientCAs != nil {
			yaml += "    client_ca_file: ca.crt\n"
		}
		path := filepath.Join(dir, "config.yaml")
		if err := os.WriteFile(path, []byte(yaml+"policy:\n  default_action: deny\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		cfg, err := config.Load(path, nil)
		if err != nil {
			t.Fatal(err)
		}
		c, err := LoadCertificate(cfg)
		return c, dir, err
	}

	for _, tc := range []struct {
		name           string
		cert, key, cas []byte
		chain          int
		clientCAs      bool
		notAfter       time.Time
	}{
		{"PKCS #8", pair.CertPEM, pair.KeyPEM, nil, 1, false, pair.Leaf.NotAfter},
		{"SEC 1", pair.CertPEM, block("EC PRIVATE KEY", sec1), nil, 1, false, pair.Leaf.NotAfter},
		{"PKCS #1", rsaPair.CertPEM, block("RSA PRIVATE KEY", x509.MarshalPKCS1PrivateKey(rsaPair.Key.(*rsa.PrivateKey))), nil, 1, false, rsaPair.Leaf.NotAfter},
		// The certificates in order, the first one the listener's, and
		// the blocks of other types skipped.
		{"chain", join(block("EC PARAMETERS", []byte{6, 8, 42, 134, 72, 206, 61, 3, 1, 7}), pair.CertPEM, ca.PEM), join(pair.CertPEM, pair.KeyPEM), nil, 2, false, pair.Leaf.NotAfter},
		// The text that OpenSSL writes around the blocks.
		{"text around the blocks", join([]byte("Bag Attributes\n    localKeyID: 01\nsubject=CN=tessera.example.com\nissuer=CN=Example CA\n"), pair.CertPEM, []byte("subject=CN=Example CA\n"), ca.PEM, []byte("\n# end\n")), join([]byte("Key Attributes: <No Attributes>\n"), pair.KeyPEM), nil, 2, false, pair.Leaf.NotAfter},
		{"client CAs", pair.CertPEM, pair.KeyPEM, join(ca.PEM, other.CertPEM), 1, true, pair.Leaf.NotAfter},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _, err := load(t, tc.cert, tc.key, tc.cas)
			if err != nil {
				t.Fatal(err)
			}
			config := c.version.config
			if len(config.Certificates) != 1 || len(config.Certificates[0].Certificate) != tc.chain || c.NotAfter() != tc.notAfter {
				t.Fatalf("certificates %d, chain %d, not after %v", len(config.Certificates), len(config.Certificates[0].Certificate), c.NotAfter())
			}
			if wantAuth := map[bool]tls.ClientAuthType{false: tls.NoClientCert, true: tls.RequireAndVerifyClientCert}[tc.clientCAs]; config.ClientAuth != wantAuth || (config.ClientCAs != nil) != tc.clientCAs {
				t.Fatalf("client authentication %v", config.ClientAuth)
			}
			if config.MinVersion != tls.VersionTLS12 || !config.SessionTicketsDisabled {
				t.Fatalf("minimum version %x, session tickets disabled %t", config.MinVersion, config.SessionTicketsDisabled)
			}
		})
	}

	const (
		certAt = "server.tls.cert_file (line 3, column 16): "
		keyAt  = "server.tls.key_file (line 4, column 15): "
		casAt  = "server.tls.client_ca_file (line 5, column 21): "
	)
	for _, tc := range []struct {
		name           string
		cert, key, cas []byte
		want           string
	}{
		{"no certificate file", nil, pair.KeyPEM, nil, certAt + "the file does not exist"},
		{"no key file", pair.CertPEM, nil, nil, keyAt + "the file does not exist"},
		{"not PEM", []byte("tessera-secret-content\n"), pair.KeyPEM, nil, certAt + "the file has no PEM certificate"},
		{"a key for a certificate", pair.KeyPEM, pair.KeyPEM, nil, certAt + "the file has no PEM certificate"},
		{"invalid certificate", block("CERTIFICATE", []byte("tessera-secret-content")), pair.KeyPEM, nil, certAt + "certificate 1 of the file is not a valid X.509 certificate"},
		{"invalid second certificate", join(pair.CertPEM, block("CERTIFICATE", []byte("x"))), pair.KeyPEM, nil, certAt + "certificate 2 of the file is not a valid X.509 certificate"},
		{"too large", large, pair.KeyPEM, nil, certAt + "the file is larger than 1 MiB"},
		{"no key", pair.CertPEM, pair.CertPEM, nil, keyAt + "the file has no PEM private key"},
		{"incomplete last certificate", join(pair.CertPEM, ca.PEM[:len(ca.PEM)/2]), pair.KeyPEM, nil, certAt + "the file has an incomplete PEM block"},
		{"incomplete certificate between two", join(pair.CertPEM, ca.PEM[:len(ca.PEM)/2], other.CertPEM), pair.KeyPEM, nil, certAt + "the file has an incomplete PEM block"},
		{"incomplete key", pair.CertPEM, pair.KeyPEM[:len(pair.KeyPEM)/2], nil, keyAt + "the file has an incomplete PEM block"},
		{"incomplete client CA", pair.CertPEM, pair.KeyPEM, join(ca.PEM, other.CertPEM[:len(other.CertPEM)-10]), casAt + "the file has an incomplete PEM block"},
		{"encrypted key", pair.CertPEM, block("ENCRYPTED PRIVATE KEY", []byte("x")), nil, keyAt + "the private key is encrypted"},
		{"legacy encrypted key", pair.CertPEM, legacy, nil, keyAt + "the private key is encrypted"},
		{"invalid key", pair.CertPEM, block("PRIVATE KEY", []byte("tessera-secret-content")), nil, keyAt + "the private key is not valid"},
		{"key of another certificate", pair.CertPEM, other.KeyPEM, nil, keyAt + "the private key does not match the certificate"},
		{"key that cannot sign", pair.CertPEM, block("PRIVATE KEY", x25519PKCS8), nil, keyAt + "the private key is of a type that TLS cannot use"},
		{"client CAs without a certificate", pair.CertPEM, pair.KeyPEM, pair.KeyPEM, casAt + "the file has no PEM certificate"},
		{"empty client CAs", pair.CertPEM, pair.KeyPEM, []byte{}, casAt + "the file has no PEM certificate"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, dir, err := load(t, tc.cert, tc.key, tc.cas)
			var invalid *config.Error
			if !errors.As(err, &invalid) || err.Error() != tc.want {
				t.Fatalf("error %v, want %q", err, tc.want)
			}
			if strings.Contains(err.Error(), dir) || strings.Contains(err.Error(), "tessera-secret-content") {
				t.Fatalf("the error repeats a path or the content: %v", err)
			}
		})
	}

	// A directory is not a file.
	t.Run("directory", func(t *testing.T) {
		_, dir, _ := load(t, pair.CertPEM, pair.KeyPEM, nil)
		if err := os.Remove(filepath.Join(dir, "tls.key")); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(filepath.Join(dir, "tls.key"), 0o700); err != nil {
			t.Fatal(err)
		}
		cfg, err := config.Load(filepath.Join(dir, "config.yaml"), nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := LoadCertificate(cfg); err == nil || err.Error() != keyAt+"not a regular file" {
			t.Fatalf("error %v", err)
		}
	})

	// Without server.tls, nothing is read.
	if c, err := LoadCertificate(mustConfig(t, "policy: {default_action: deny}\n")); c != nil || err != nil {
		t.Fatalf("without server.tls: %v, %v", c, err)
	}
}
