package cli

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/gtriggiano/tessera/internal/mmdbtest"
)

// metricsConfig denies AS 64500 and allows the others, and declares an
// upstream header and three custom metrics.
const metricsConfig = `enrichment:
  geo:
    database: geo.mmdb
  asn:
    database: asn.mmdb
sets:
  watched:
    type: asn
    values: [64500]
policy:
  default_action: allow
  rules:
    - name: hosting
      action: deny
      when: asn.number == 64500
upstream:
  headers:
    x-client-country: geo.country.code
metrics:
  custom:
    tagged:
      when: request.headers["x-tag"] != ""
      labels:
        tag: request.headers["x-tag"]
      max_series: 10
    by_country:
      description: Decisions by country.
      labels:
        country: geo.country.code
        action: decision.action
        tag: request.headers["x-tag"]
      max_series: 1000
    denials:
      when: decision.action == "deny"
      labels:
        rule: decision.rule
        asn: 'sets.watched.contains(asn.number) ? string(asn.number) : "other"'
      max_series: 50
`

// The last block of tessera eval shows, for every decision, the series that
// each custom metric counts it in, or why it does not count it.
func TestEvalMetrics(t *testing.T) {
	path := writeDatabases(t, metricsConfig, mmdbtest.CityDatabase(6), mmdbtest.ASNDatabase())
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		// Values are escaped as in the exposition format.
		{"allowed", []string{"--ip", "192.0.2.7", "--header", `x-tag: a"b\c`}, `asn.number  64496

hosting  false

decision: allow (rule default, reason default)

x-client-country  "IT"

tessera_x_by_country_total{action="allow",country="IT",tag="a\"b\\c"}
tessera_x_denials_total  not counted (when is false)
tessera_x_tagged_total{tag="a\"b\\c"}
`},
		// A label that fails is -, and shows its cause; a condition that
		// fails counts nothing.
		{"denied", []string{"--ip", "198.51.100.7"}, `asn.number  64500

hosting  true -> deny

decision: deny (rule hosting, reason rule)
response: status 403

tessera_x_by_country_total{action="deny",country="US",tag="-"}  failed: tag (expression)
tessera_x_denials_total{asn="64500",rule="hosting"}
tessera_x_tagged_total  not counted (when is indeterminate: expression)
`},
		// The failed labels in the order of their names.
		{"no client address", []string{}, `asn.number  missing

hosting  indeterminate: client_ip_missing -> deny

decision: deny (rule hosting, reason error: client_ip_missing)
response: status 403

tessera_x_by_country_total{action="deny",country="-",tag="-"}  failed: country (client_ip_missing), tag (expression)
tessera_x_denials_total{asn="-",rule="hosting"}  failed: asn (client_ip_missing)
tessera_x_tagged_total  not counted (when is indeterminate: expression)
`},
		// An empty string is - without a failure.
		{"empty value", []string{"--header", "x-tag:"}, `asn.number  missing

hosting  indeterminate: client_ip_missing -> deny

decision: deny (rule hosting, reason error: client_ip_missing)
response: status 403

tessera_x_by_country_total{action="deny",country="-",tag="-"}  failed: country (client_ip_missing)
tessera_x_denials_total{asn="-",rule="hosting"}  failed: asn (client_ip_missing)
tessera_x_tagged_total  not counted (when is false)
`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, out, errOut := execute(append([]string{"eval", "--config", path}, tc.args...))
			if code != 0 || errOut != "" || out != tc.want {
				t.Fatalf("code=%d stderr=%q\nstdout:\n%s\nwant:\n%s", code, errOut, out, tc.want)
			}
		})
	}
	code, out, errOut := execute([]string{"eval", "--config", path, "--ip", "198.51.100.7", "--output", "json"})
	if code != 0 || errOut != "" {
		t.Fatalf("code=%d stderr=%q", code, errOut)
	}
	var got struct {
		Metrics []map[string]any `json:"metrics"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err)
	}
	want := []map[string]any{
		{"name": "tessera_x_by_country_total", "counted": true, "labels": map[string]any{"action": "deny", "country": "US", "tag": "-"}, "errors": map[string]any{"tag": "expression"}},
		{"name": "tessera_x_denials_total", "counted": true, "labels": map[string]any{"asn": "64500", "rule": "hosting"}},
		{"name": "tessera_x_tagged_total", "counted": false, "when": "indeterminate", "cause": "expression"},
	}
	if !reflect.DeepEqual(got.Metrics, want) {
		t.Errorf("metrics %v\nwant %v", got.Metrics, want)
	}
	code, out, _ = execute([]string{"eval", "--config", path, "--ip", "192.0.2.7", "--output", "json"})
	var allowed struct {
		Metrics []map[string]any `json:"metrics"`
	}
	if err := json.Unmarshal([]byte(out), &allowed); code != 0 || err != nil || len(allowed.Metrics) != 3 || !reflect.DeepEqual(allowed.Metrics[1], map[string]any{"name": "tessera_x_denials_total", "counted": false, "when": "false"}) {
		t.Errorf("when false: %v, %v", allowed.Metrics, err)
	}
	// Without custom metrics, neither the block nor the field.
	plain := writeConfig(t, "policy:\n  default_action: allow\n")
	if _, out, _ := execute([]string{"eval", "--config", plain}); out != "decision: allow (rule default, reason default)\n" {
		t.Errorf("text without metrics: %q", out)
	}
	if _, out, _ := execute([]string{"eval", "--config", plain, "--output", "json"}); out != `{"attributes":[],"rules":[],"decision":{"action":"allow","enforced":true,"rule":"default","reason":"default"}}`+"\n" {
		t.Errorf("JSON without metrics: %q", out)
	}
}

// config validate prints the largest number of series of each custom
// metric, in the order of the names, and their sum, and warns about the
// labels whose values clients choose.
func TestConfigValidateMetrics(t *testing.T) {
	path := writeDatabases(t, metricsConfig, mmdbtest.CityDatabase(6), mmdbtest.ASNDatabase())
	code, out, errOut := execute([]string{"config", "validate", "--config", path})
	wantOut := `tessera_x_by_country_total: at most 1000 series
tessera_x_denials_total: at most 50 series
tessera_x_tagged_total: at most 10 series
custom metrics: at most 1060 series
configuration valid
`
	wantErr := `tessera: warning: metrics.custom.tagged.labels.tag (line 24, column 14): the label reads request.headers, whose values clients choose: only max_series bounds its series
tessera: warning: metrics.custom.by_country.labels.tag (line 31, column 14): the label reads request.headers, whose values clients choose: only max_series bounds its series
`
	if code != 0 || out != wantOut || errOut != wantErr {
		t.Fatalf("code=%d\nstdout:\n%s\nstderr:\n%s", code, out, errOut)
	}
}
