package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/gtriggiano/tessera/internal/app"
	"github.com/gtriggiano/tessera/internal/config"
	"github.com/gtriggiano/tessera/internal/tlstest"
)

// tlsConfig reads tls.crt, tls.key and ca.crt next to the configuration.
const tlsConfig = `server:
  tls:
    cert_file: tls.crt
    key_file: tls.key
    client_ca_file: ca.crt
policy:
  default_action: deny
`

// writeTLS writes the configuration yaml, the certificate and the key of p
// and the certificate authority ca in a directory of their own, and returns
// the path of the configuration.
func writeTLS(t *testing.T, yaml string, p *tlstest.Pair, ca *tlstest.Authority) string {
	t.Helper()
	path := writeConfig(t, yaml)
	dir := filepath.Dir(path)
	tlstest.WriteFile(t, filepath.Join(dir, "tls.crt"), p.CertPEM, time.Time{})
	tlstest.WriteFile(t, filepath.Join(dir, "tls.key"), p.KeyPEM, time.Time{})
	tlstest.WriteFile(t, filepath.Join(dir, "ca.crt"), ca.PEM, time.Time{})
	return path
}

func TestConfigValidateTLS(t *testing.T) {
	ca := tlstest.NewAuthority(t, "tessera test CA")
	pair := ca.Issue(t, tlstest.Leaf{})
	path := writeTLS(t, tlsConfig, pair, ca)
	code, out, errOut := execute([]string{"config", "validate", "--config", path})
	if code != 0 || out != "configuration valid\n" || errOut != "" {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, out, errOut)
	}

	// Every file is read: one that cannot be used is a configuration error
	// at its key, without its path.
	dir := filepath.Dir(path)
	tlstest.WriteFile(t, filepath.Join(dir, "tls.key"), ca.Issue(t, tlstest.Leaf{}).KeyPEM, time.Time{})
	code, out, errOut = execute([]string{"config", "validate", "--config", path})
	if code != 2 || out != "" || errOut != "tessera: server.tls.key_file (line 4, column 15): the private key does not match the certificate\n" {
		t.Fatalf("another key: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	if err := os.Remove(filepath.Join(dir, "ca.crt")); err != nil {
		t.Fatal(err)
	}
	tlstest.WriteFile(t, filepath.Join(dir, "tls.key"), pair.KeyPEM, time.Time{})
	code, out, errOut = execute([]string{"config", "validate", "--config", path})
	if code != 2 || out != "" || errOut != "tessera: server.tls.client_ca_file (line 5, column 21): the file does not exist\n" || strings.Contains(errOut, dir) {
		t.Fatalf("missing client CAs: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
	// config print reads no file of server.tls.
	code, out, errOut = execute([]string{"config", "print", "--config", path})
	if code != 0 || errOut != "" || !strings.Contains(out, "  tls:\n    cert_file: "+filepath.Join(dir, "tls.crt")+"\n    key_file: "+filepath.Join(dir, "tls.key")+"\n    client_ca_file: "+filepath.Join(dir, "ca.crt")+"\n    min_version: \"1.2\"\n") {
		t.Fatalf("config print: code=%d stdout=%q stderr=%q", code, out, errOut)
	}

	// A certificate that has expired is a warning, in the order of the
	// file: the configuration stays valid.
	expired := ca.Issue(t, tlstest.Leaf{NotBefore: time.Now().Add(-48 * time.Hour), NotAfter: time.Now().Add(-time.Hour)})
	path = writeTLS(t, "sets:\n  office: {type: cidr, values: [192.0.2.0/24]}\n"+tlsConfig, expired, ca)
	code, out, errOut = execute([]string{"config", "validate", "--config", path})
	if code != 0 || out != "configuration valid\n" || errOut != "tessera: warning: sets.office (line 2, column 3): the set is not used by any rule, upstream header, decision field or custom metric\n"+
		"tessera: warning: server.tls.cert_file (line 5, column 16): the certificate has expired\n" {
		t.Fatalf("expired: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
}

// serve loads the certificate before it runs: an invalid one is a
// configuration error, and the loaded certificate reaches the server.
func TestServeTLSCertificate(t *testing.T) {
	ca := tlstest.NewAuthority(t, "tessera test CA")
	pair := ca.Issue(t, tlstest.Leaf{})
	path := writeTLS(t, tlsConfig, pair, ca)
	tlstest.WriteFile(t, filepath.Join(filepath.Dir(path), "tls.crt"), []byte("not a certificate\n"), time.Time{})
	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), []string{"serve", "--config", path}, Options{Out: &stdout, Err: &stderr, Serve: noServe(t)})
	if code != 2 || stdout.Len() != 0 || stderr.String() != "tessera: server.tls.cert_file (line 3, column 16): the file has no PEM certificate\n" {
		t.Fatalf("invalid certificate: code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}

	path = writeTLS(t, tlsConfig, pair, ca)
	var got app.Options
	stderr.Reset()
	code = Run(context.Background(), []string{"serve", "--config", path}, Options{Out: &stdout, Err: &stderr, Serve: func(_ *config.Config, opts app.Options) error {
		got = opts
		return nil
	}})
	if code != 0 || got.Certificate == nil || !got.Certificate.NotAfter().Equal(pair.Leaf.NotAfter) {
		t.Fatalf("code=%d stderr=%q certificate=%v", code, stderr.String(), got.Certificate)
	}
}

// serve writes a certificate that has expired as a config_warning event,
// then serves it.
func TestServeExpiredCertificate(t *testing.T) {
	ca := tlstest.NewAuthority(t, "tessera test CA")
	expired := ca.Issue(t, tlstest.Leaf{NotBefore: time.Now().Add(-48 * time.Hour), NotAfter: time.Now().Add(-time.Hour)})
	path := writeTLS(t, strings.Replace(serveConfig, "  drain_delay: 0s\n", "  drain_delay: 0s\n  tls:\n    cert_file: tls.crt\n    key_file: tls.key\n", 1), expired, ca)
	signals := make(chan os.Signal, 1)
	var stdout, stderr syncBuffer
	exit := make(chan int, 1)
	go func() {
		exit <- Run(context.Background(), []string{"serve", "--config", path}, Options{Out: &stdout, Err: &stderr, Signals: signals, Serve: realServe(&ephemeral{bound: map[string]string{}})})
	}()
	deadline := time.Now().Add(10 * time.Second)
	for !strings.Contains(stdout.String(), " msg=ready\n") {
		if time.Now().After(deadline) {
			t.Fatalf("no ready event: %q", stdout.String())
		}
		time.Sleep(5 * time.Millisecond)
	}
	signals <- syscall.SIGTERM
	select {
	case code := <-exit:
		lines := strings.Split(stdout.String(), "\n")
		if code != 0 || stderr.String() != "" || len(lines) < 3 ||
			!strings.HasSuffix(lines[1], ` level=warn msg=config_warning key=server.tls.cert_file warning="the certificate has expired"`) ||
			!strings.Contains(lines[2], " level=info msg=certificate_loaded not_after="+expired.Leaf.NotAfter.UTC().Format(time.RFC3339)+" duration_ms=") {
			t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
		}
	case <-time.After(10 * time.Second):
		t.Fatal("serve did not stop after a signal")
	}
}
