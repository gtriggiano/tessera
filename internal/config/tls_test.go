package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTLS(t *testing.T) {
	for _, tc := range []struct {
		name, yaml string
		want       *TLS
	}{
		{"absent", "", nil},
		{"defaults", "server:\n  tls:\n    cert_file: /etc/tessera/tls.crt\n    key_file: /etc/tessera/tls.key\n",
			&TLS{CertFile: "/etc/tessera/tls.crt", KeyFile: "/etc/tessera/tls.key", MinVersion: "1.2"}},
		{"every key", "server:\n  tls:\n    cert_file: tls.crt\n    key_file: tls.key\n    client_ca_file: ca.crt\n    min_version: \"1.3\"\n",
			&TLS{CertFile: "tls.crt", KeyFile: "tls.key", ClientCAFile: "ca.crt", MinVersion: "1.3"}},
		{"version 1.2", "server: {tls: {cert_file: a, key_file: b, min_version: '1.2'}}\n", &TLS{CertFile: "a", KeyFile: "b", MinVersion: "1.2"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := mustParse(t, tc.yaml+"policy: {default_action: deny}\n", nil)
			switch {
			case tc.want == nil && c.Server.TLS != nil:
				t.Fatalf("got %+v, want no block", *c.Server.TLS)
			case tc.want != nil && (c.Server.TLS == nil || *c.Server.TLS != *tc.want):
				t.Fatalf("got %+v, want %+v", c.Server.TLS, *tc.want)
			}
			// The printed configuration reads back the same, without
			// client_ca_file when the file does not write it.
			printed, err := c.Redacted()
			if err != nil {
				t.Fatal(err)
			}
			again := mustParse(t, string(printed), nil)
			if (again.Server.TLS == nil) != (tc.want == nil) || tc.want != nil && *again.Server.TLS != *tc.want {
				t.Fatalf("printed\n%s\nreads back as %+v", printed, again.Server.TLS)
			}
			if tc.want != nil && tc.want.ClientCAFile == "" && strings.Contains(string(printed), "client_ca_file") {
				t.Fatalf("printed\n%s\nhas client_ca_file", printed)
			}
		})
	}
}

func TestTLSPrinted(t *testing.T) {
	c := mustParse(t, "server:\n  tls:\n    cert_file: tls.crt\n    key_file: tls.key\npolicy: {default_action: deny}\n", nil)
	printed, err := c.Redacted()
	if err != nil {
		t.Fatal(err)
	}
	// The version is quoted: unquoted, YAML would read a number.
	if want := "  shutdown_timeout: 20s\n  tls:\n    cert_file: tls.crt\n    key_file: tls.key\n    min_version: \"1.2\"\nadmin:\n"; !strings.Contains(string(printed), want) {
		t.Fatalf("printed\n%s\nwant\n%s", printed, want)
	}
}

func TestInvalidTLS(t *testing.T) {
	const deny = "policy: {default_action: deny}\n"
	for _, tc := range []struct{ name, yaml, want string }{
		{"empty block", "server:\n  tls: {}\n", "server.tls.cert_file (line 2, column 3): required"},
		{"no certificate", "server:\n  tls:\n    key_file: tls.key\n", "server.tls.cert_file (line 2, column 3): required"},
		{"no key", "server:\n  tls:\n    cert_file: tls.crt\n", "server.tls.key_file (line 2, column 3): required"},
		{"empty certificate", "server:\n  tls:\n    cert_file: \"\"\n    key_file: tls.key\n", "server.tls.cert_file (line 3, column 16): must not be empty"},
		{"empty key", "server:\n  tls:\n    cert_file: tls.crt\n    key_file: ''\n", "server.tls.key_file (line 4, column 15): must not be empty"},
		{"empty client CAs", "server:\n  tls:\n    cert_file: tls.crt\n    key_file: tls.key\n    client_ca_file: \"\"\n", "server.tls.client_ca_file (line 5, column 21): must not be empty"},
		{"control character", "server:\n  tls:\n    cert_file: \"tls\\n" + secret + "\"\n    key_file: tls.key\n", "server.tls.cert_file (line 3, column 16): expected a path"},
		{"unknown key", "server:\n  tls:\n    cert_file: tls.crt\n    key_file: tls.key\n    ca_file: ca.crt\n", "server.tls.ca_file (line 5, column 5): unknown key"},
		{"version", "server:\n  tls:\n    cert_file: tls.crt\n    key_file: tls.key\n    min_version: \"1.1\"\n", `server.tls.min_version (line 5, column 18): expected "1.2" or "1.3"`},
		{"version without quotes", "server:\n  tls:\n    cert_file: tls.crt\n    key_file: tls.key\n    min_version: 1.3\n", "server.tls.min_version (line 5, column 18): expected a string; YAML reads this value as a number: write it in quotes"},
		{"version as a name", "server:\n  tls:\n    cert_file: tls.crt\n    key_file: tls.key\n    min_version: TLS1.3\n", `server.tls.min_version (line 5, column 18): expected "1.2" or "1.3"`},
		{"null", "server:\n  tls: ~\n", "server.tls (line 2, column 8): null is not allowed; omit the key to use its default"},
		{"not a mapping", "server:\n  tls: true\n", "server.tls (line 2, column 8): expected a mapping"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := parse(t, tc.yaml+deny, nil)
			if err == nil || err.Error() != tc.want {
				t.Fatalf("error %v, want %q", err, tc.want)
			}
		})
	}
}

// Load makes the paths of server.tls relative to the configuration file.
func TestLoadTLSPaths(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	yaml := "server:\n  tls:\n    cert_file: tls/tls.crt\n    key_file: /etc/tessera/tls.key\n    client_ca_file: ../ca.crt\npolicy: {default_action: deny}\n"
	if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := Load(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := TLS{CertFile: filepath.Join(dir, "tls", "tls.crt"), KeyFile: "/etc/tessera/tls.key", ClientCAFile: filepath.Join(filepath.Dir(dir), "ca.crt"), MinVersion: "1.2"}
	if *c.Server.TLS != want {
		t.Fatalf("got %+v, want %+v", *c.Server.TLS, want)
	}
}

// WarnAt places a warning at the position of its key, in the order of the
// file among the other warnings.
func TestWarnAt(t *testing.T) {
	c := mustParse(t, "sets:\n  office: {type: cidr, values: []}\nserver:\n  tls:\n    cert_file: tls.crt\n    key_file: tls.key\npolicy: {default_action: deny}\nenrichment:\n  user_agent: {}\n", nil)
	// Twice: the same warning is added once.
	c.WarnAt("server.tls.cert_file", "the certificate has expired")
	c.WarnAt("server.tls.cert_file", "the certificate has expired")
	var got []string
	for _, w := range c.Warnings() {
		got = append(got, w.String())
	}
	want := []string{
		"sets.office (line 2, column 3): the set is not used by any rule, upstream header, decision field or custom metric",
		"server.tls.cert_file (line 5, column 16): the certificate has expired",
		"enrichment.user_agent (line 9, column 3): the enrichment is not used by any rule, upstream header, decision field or custom metric",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("warnings:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
