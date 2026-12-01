//go:build e2e

package e2e

import (
	"bufio"
	"crypto/tls"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gtriggiano/tessera/internal/tlstest"
)

// envoyStat returns the value of the statistic name of Envoy, on its admin
// interface admin, or "" when Envoy does not have it.
func envoyStat(t *testing.T, admin, name string) string {
	t.Helper()
	resp, err := http.Get("http://" + admin + "/stats")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	sc := bufio.NewScanner(resp.Body)
	for sc.Scan() {
		if value, ok := strings.CutPrefix(sc.Text(), name+": "); ok {
			return value
		}
	}
	return ""
}

// TestEnvoyTLS sends requests through Envoy to tessera over TLS, with a
// client certificate: Envoy checks the certificate of tessera and its name,
// and tessera the certificate of Envoy. With the defaults of both, they
// negotiate TLS 1.2; with server.tls.min_version "1.3" and Envoy's tls_params
// offering TLS 1.3, TLS 1.3. A client without a certificate fails its
// handshake, which /metrics counts.
func TestEnvoyTLS(t *testing.T) {
	e := setUp(t)
	source, err := os.ReadFile(filepath.Join("testdata", "tls.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	envoySource, err := os.ReadFile(filepath.Join("testdata", "envoy-tls.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	// The certificates and the keys, in a directory that the users of both
	// images can read, mounted in both containers.
	servers, clients := tlstest.NewAuthority(t, "tessera e2e server CA"), tlstest.NewAuthority(t, "tessera e2e client CA")
	server := servers.Issue(t, tlstest.Leaf{DNSNames: []string{"tessera.example.com"}})
	envoy := clients.Issue(t, tlstest.Leaf{Client: true})
	for _, tc := range []struct {
		name string
		// The configuration of tessera and of Envoy, from those of
		// testdata, and the version of TLS that they negotiate.
		tessera, envoy func(string) string
		version        string
	}{
		{"defaults", func(s string) string { return s }, func(s string) string { return s }, "TLSv1.2"},
		{"TLS 1.3",
			func(s string) string {
				return strings.Replace(s, "    client_ca_file: tls/client-ca.crt\n", "    client_ca_file: tls/client-ca.crt\n    min_version: \"1.3\"\n", 1)
			},
			func(s string) string {
				return strings.Replace(s, "          common_tls_context:\n", "          common_tls_context:\n            tls_params:\n              tls_minimum_protocol_version: TLSv1_3\n              tls_maximum_protocol_version: TLSv1_3\n", 1)
			},
			"TLSv1.3"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "tls")
			if err := os.Mkdir(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			for name, data := range map[string][]byte{
				"tls.crt": server.CertPEM, "tls.key": server.KeyPEM, "client-ca.crt": clients.PEM,
				"envoy.crt": envoy.CertPEM, "envoy.key": envoy.KeyPEM, "server-ca.crt": servers.PEM,
				"envoy.yaml": []byte(tc.envoy(string(envoySource))),
			} {
				tlstest.WriteFile(t, filepath.Join(dir, name), data, time.Time{})
			}
			config := filepath.Join(t.TempDir(), "config.yaml")
			tlstest.WriteFile(t, config, []byte(tc.tessera(string(source))), time.Time{})
			suffix := map[string]string{"defaults": "defaults", "TLS 1.3": "tls13"}[tc.name]

			tessera := e.run(t, "tessera-tls-"+suffix, "--network-alias", "tessera", "--read-only",
				"--volume", config+":/etc/tessera/config.yaml:ro", "--volume", dir+":/etc/tessera/tls:ro",
				"--publish", "127.0.0.1::9090", "--publish", "127.0.0.1::9001", e.tessera)
			admin := hostAddress(t, tessera, "9090/tcp")
			poll(t, "http://"+admin+"/readyz", func(status int) bool { return status == http.StatusOK })
			proxy := e.run(t, "envoy-tls-"+suffix, "--volume", dir+":/etc/envoy/tls:ro", "--publish", "127.0.0.1::8080", "--publish", "127.0.0.1::9901",
				e.envoy, "-c", "/etc/envoy/tls/envoy.yaml")
			front := hostAddress(t, proxy, "8080/tcp")
			// Until Envoy reaches tessera, it answers 503.
			status, body := poll(t, "http://"+front+"/", func(status int) bool { return status != http.StatusServiceUnavailable })
			if status != http.StatusOK || body != "upstream\n" {
				t.Fatalf("www.example.com through Envoy: %d %q, want 200 from the upstream", status, body)
			}
			req, err := http.NewRequest(http.MethodGet, "http://"+front+"/", nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Host = "api.example.com"
			resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
			if err != nil {
				t.Fatal(err)
			}
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusForbidden {
				t.Fatalf("api.example.com through Envoy: %d, want tessera's 403", resp.StatusCode)
			}
			// The version that Envoy negotiated with tessera.
			envoyAdmin := hostAddress(t, proxy, "9901/tcp")
			for _, version := range []string{"TLSv1.2", "TLSv1.3"} {
				got := envoyStat(t, envoyAdmin, "cluster.tessera.ssl.versions."+version)
				if negotiated := got != "" && got != "0"; negotiated != (version == tc.version) {
					t.Errorf("cluster.tessera.ssl.versions.%s = %q, want TLS connections only with %s", version, got, tc.version)
				}
			}

			series := scrapeSeries(t, admin)
			if got := series["tessera_tls_certificate_not_after_timestamp_seconds"]; got != float64(server.Leaf.NotAfter.Unix()) {
				t.Errorf("tessera_tls_certificate_not_after_timestamp_seconds = %v, want %v", got, server.Leaf.NotAfter.Unix())
			}
			if got := series["tessera_tls_handshake_errors_total"]; got != 0 {
				t.Errorf("tessera_tls_handshake_errors_total = %v after Envoy's calls, want 0", got)
			}
			// A client without a certificate.
			conn, err := tls.Dial("tcp", hostAddress(t, tessera, "9001/tcp"), &tls.Config{RootCAs: servers.Pool(), ServerName: "tessera.example.com", NextProtos: []string{"h2"}})
			if err == nil {
				_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
				_, err = conn.Read(make([]byte, 1))
				_ = conn.Close()
			}
			if err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
				t.Fatalf("a client without a certificate: %v", err)
			}
			deadline := time.Now().Add(within)
			for scrapeSeries(t, admin)["tessera_tls_handshake_errors_total"] != 1 {
				if time.Now().After(deadline) {
					t.Fatalf("tessera_tls_handshake_errors_total = %v, want 1", scrapeSeries(t, admin)["tessera_tls_handshake_errors_total"])
				}
				time.Sleep(200 * time.Millisecond)
			}
			logs := docker(t, "logs", tessera)
			if want := " level=info msg=certificate_loaded not_after=" + server.Leaf.NotAfter.UTC().Format(time.RFC3339) + " duration_ms="; !strings.Contains(logs, want) {
				t.Fatalf("no%s event in the logs of tessera:\n%s", want, logs)
			}
		})
	}
}
