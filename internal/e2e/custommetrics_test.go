//go:build e2e

package e2e

import (
	"io"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// scrapeSeries returns the value of each tessera_ series of /metrics, on the
// admin endpoint admin, by the series as /metrics writes it.
func scrapeSeries(t *testing.T, admin string) map[string]float64 {
	t.Helper()
	resp, err := http.Get("http://" + admin + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]float64{}
	for line := range strings.Lines(string(body)) {
		if !strings.HasPrefix(line, "tessera_") {
			continue
		}
		i := strings.LastIndexByte(line, ' ')
		v, err := strconv.ParseFloat(strings.TrimSpace(line[i+1:]), 64)
		if err != nil {
			t.Fatalf("/metrics: %q", line)
		}
		out[line[:i]] = v
	}
	return out
}

// TestEnvoyCustomMetrics decides requests through Envoy with a custom metric
// of the decisions by host and action: /metrics shows the series of each
// host and action, with the decisions that tessera counted after it answered
// Envoy.
func TestEnvoyCustomMetrics(t *testing.T) {
	e := setUp(t)
	config, err := filepath.Abs(filepath.Join("testdata", "custommetrics.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	tessera, front := e.start(t, "custommetrics", config)
	admin := hostAddress(t, tessera, "9090/tcp")
	if got := scrapeSeries(t, admin)[`tessera_custom_metric_dropped_total`]; got != 0 {
		t.Fatalf("tessera_custom_metric_dropped_total = %v", got)
	}
	client := &http.Client{Timeout: 10 * time.Second}
	for _, r := range []struct {
		host, path string
		status     int
	}{
		{"shop.example.com", "/", http.StatusOK},
		{"shop.example.com", "/catalog", http.StatusOK},
		{"shop.example.com", "/", http.StatusOK},
		{"shop.example.com", "/admin/users", http.StatusForbidden},
		{"shop.example.com", "/admin/orders", http.StatusForbidden},
		{"api.example.com", "/v1/orders", http.StatusOK},
		{"example.com", "/", http.StatusOK},
	} {
		req, err := http.NewRequest(http.MethodGet, "http://"+front+r.path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Host = r.host
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != r.status {
			t.Fatalf("%s%s: status %d, want %d", r.host, r.path, resp.StatusCode, r.status)
		}
	}
	want := map[string]float64{
		`tessera_x_decisions_total{action="allow",host="shop.example.com"}`: 3,
		`tessera_x_decisions_total{action="deny",host="shop.example.com"}`:  2,
		`tessera_x_decisions_total{action="allow",host="api.example.com"}`:  1,
		`tessera_x_decisions_total{action="allow",host="other"}`:            1,
	}
	deadline := time.Now().Add(within)
	for {
		got := scrapeSeries(t, admin)
		missing := ""
		for series, v := range want {
			if got[series] != v {
				missing = series
				break
			}
		}
		if missing == "" {
			if got[`tessera_custom_metric_dropped_total`] != 0 || got[`tessera_custom_metric_overflow_total{metric="decisions"}`] != 0 {
				t.Fatalf("dropped %v, overflow %v", got[`tessera_custom_metric_dropped_total`], got[`tessera_custom_metric_overflow_total{metric="decisions"}`])
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s = %v after %v, want %v", missing, got[missing], within, want[missing])
		}
		time.Sleep(200 * time.Millisecond)
	}
}
