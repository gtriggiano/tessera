package app

import (
	"context"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	authv3 "github.com/envoyproxy/go-control-plane/envoy/service/auth/v3"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
)

// customMetricsConfig reads the example databases from dir, denies the paths
// under /admin and allows the others, and declares two custom metrics: the
// decisions by host and action, at most two series, and the denials by rule,
// country and browser.
func customMetricsConfig(dir string) string {
	return `server:
  listen: ` + grpcPlaceholder + `
  drain_delay: 0s
admin:
  listen: ` + adminPlaceholder + `
log:
  decisions: all
  decision_fields:
    country: geo.country.code
client_ip:
  from: x_forwarded_for
  trusted_hops: 0
enrichment:
  geo:
    database: ` + filepath.Join(dir, "geo.mmdb") + `
  asn:
    database: ` + filepath.Join(dir, "asn.mmdb") + `
  user_agent: {}
policy:
  default_action: allow
  rules:
    - name: admin
      action: deny
      when: request.path.startsWith("/admin")
metrics:
  custom:
    hosts:
      description: Decisions by host and action.
      labels:
        host: request.host
        action: decision.action
      max_series: 2
    denials:
      when: decision.action == "deny" && asn.found
      labels:
        rule: decision.rule
        country: geo.country.code
        browser: ua.browser.name
        device: ua.device
      max_series: 100
`
}

// checkRequest decides a request for host and path, from the client address
// client, with the user-agent header agent.
func checkRequest(t *testing.T, conn *grpc.ClientConn, host, path, client, agent string) codes.Code {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	resp, err := authv3.NewAuthorizationClient(conn).Check(ctx, &authv3.CheckRequest{Attributes: &authv3.AttributeContext{
		Request: &authv3.AttributeContext_Request{Http: &authv3.AttributeContext_HttpRequest{
			Method: "GET", Host: host, Path: path, Headers: map[string]string{"x-forwarded-for": client, "user-agent": agent},
		}},
	}})
	if err != nil {
		t.Error(err)
		return codes.Unknown
	}
	return codes.Code(resp.GetStatus().GetCode())
}

// workerGoroutines counts the goroutines of the workers of the custom
// metrics.
func workerGoroutines() int {
	buf := make([]byte, 1<<20)
	buf = buf[:runtime.Stack(buf, true)]
	n := 0
	for g := range strings.SplitSeq(string(buf), "\n\n") {
		if strings.Contains(g, "internal/custommetrics.(*Metrics).work") {
			n++
		}
	}
	return n
}

const firefox = "Mozilla/5.0 (X11; Linux x86_64; rv:133.0) Gecko/20100101 Firefox/133.0"

// serve counts the decisions in the custom metrics after it answers them:
// the support metrics exist from startup, the series of a custom metric from
// the first decision that it counts, a new combination of a full metric is
// an overflow, reported in custom_metric_overflow, and the workers stop at
// the shutdown.
func TestServeCustomMetrics(t *testing.T) {
	h := launch(t, customMetricsConfig(writeExampleDatabases(t)), Options{})
	grpcAddress, adminAddress := h.addresses()
	metrics := scrape(t, adminAddress)
	for _, series := range []string{
		`tessera_custom_metric_series{metric="hosts"}`,
		`tessera_custom_metric_overflow_total{metric="denials"}`,
		`tessera_custom_metric_errors_total{cause="database_error",expression="when",metric="denials"}`,
		`tessera_custom_metric_errors_total{cause="panic",expression="labels.host",metric="hosts"}`,
		`tessera_custom_metric_dropped_total`,
	} {
		if v, ok := metrics[series]; !ok || v != 0 {
			t.Errorf("%s at startup: %v, %v", series, v, ok)
		}
	}
	if v, ok := metrics[`tessera_custom_metric_errors_total{cause="panic",expression="when",metric="hosts"}`]; ok {
		t.Errorf("a metric without when has the series of its errors: %v", v)
	}
	for series := range metrics {
		if strings.HasPrefix(series, "tessera_x_") {
			t.Errorf("%s at startup", series)
		}
	}

	// On a failure before the shutdown, the series of hosts tell which
	// decisions took its two series.
	stopped := false
	defer func() {
		if t.Failed() && !stopped {
			for series, v := range scrape(t, adminAddress) {
				if strings.Contains(series, `metric="hosts"`) || strings.HasPrefix(series, "tessera_x_hosts_total") {
					t.Logf("%s = %v", series, v)
				}
			}
		}
	}()
	conn := dialGRPC(t, grpcAddress)
	for _, r := range []struct {
		host, path, client string
		code               codes.Code
	}{
		{"www.example.com", "/", "192.0.2.7", codes.OK},
		{"www.example.com", "/", "192.0.2.7", codes.OK},
		{"shop.example.com", "/admin/users", "198.51.100.7", codes.PermissionDenied},
		// The hosts metric is full: a new combination is an overflow.
		{"api.example.com", "/", "192.0.2.7", codes.OK},
		{"api.example.com", "/admin", "", codes.PermissionDenied},
	} {
		if got := checkRequest(t, conn, r.host, r.path, r.client, firefox); got != r.code {
			t.Fatalf("%s%s: %v, want %v", r.host, r.path, got, r.code)
		}
		// The workers count decisions in any order: the hosts metric is
		// full of the first two combinations only once they are counted.
		if r.host == "shop.example.com" {
			waitUntil(t, "the first two series of hosts", func() bool {
				return scrape(t, adminAddress)[`tessera_custom_metric_series{metric="hosts"}`] == 2
			})
		}
		// The first overflow is reported before the second happens.
		if r.host == "api.example.com" && r.code == codes.OK {
			h.waitFor("custom_metric_overflow")
		}
	}
	want := map[string]float64{
		`tessera_x_hosts_total{action="allow",host="www.example.com"}`:                                     2,
		`tessera_x_hosts_total{action="deny",host="shop.example.com"}`:                                     1,
		`tessera_x_denials_total{browser="Firefox",country="US",device="desktop",rule="admin"}`:            1,
		`tessera_custom_metric_series{metric="hosts"}`:                                                     2,
		`tessera_custom_metric_series{metric="denials"}`:                                                   1,
		`tessera_custom_metric_overflow_total{metric="hosts"}`:                                             2,
		`tessera_custom_metric_errors_total{cause="client_ip_missing",expression="when",metric="denials"}`: 1,
	}
	// A worker counts the error of denials before the overflow of hosts, and
	// a scrape reads denials first: wait for both.
	waitUntil(t, "the custom metrics", func() bool {
		metrics = scrape(t, adminAddress)
		return metrics[`tessera_custom_metric_overflow_total{metric="hosts"}`]+metrics[`tessera_x_hosts_total{action="allow",host="www.example.com"}`]+metrics[`tessera_x_hosts_total{action="deny",host="shop.example.com"}`] == 5 &&
			metrics[`tessera_custom_metric_errors_total{cause="client_ip_missing",expression="when",metric="denials"}`] == 1
	})
	for series, v := range want {
		if metrics[series] != v {
			t.Errorf("%s = %v, want %v", series, metrics[series], v)
		}
	}
	n := 0
	for series := range metrics {
		if strings.HasPrefix(series, "tessera_x_") {
			n++
		}
	}
	if n != 3 {
		t.Errorf("%d series of custom metrics, want 3", n)
	}
	if workerGoroutines() == 0 {
		t.Error("no worker is running")
	}
	stopped = true
	if err := h.stop(); err != nil {
		t.Fatalf("Run: %v", err)
	}
	waitUntil(t, "the workers to return", func() bool { return workerGoroutines() == 0 })
	var overflows []string
	for _, e := range h.events() {
		if strings.Contains(e, "msg=custom_metric_overflow") {
			overflows = append(overflows, e)
		}
		if strings.Contains(e, "msg=config_warning") {
			if want := `level=warn msg=config_warning key=metrics.custom.hosts.labels.host warning="the label reads request.host, whose values clients choose: only max_series bounds its series"`; e != want {
				t.Errorf("warning %s, want %s", e, want)
			}
		}
	}
	// The first at once; the second comes within the interval, at the end of
	// the shutdown.
	wantEvents(t, overflows, []string{
		`level=warn msg=custom_metric_overflow metric=hosts overflow=1 overflow_total=1`,
		`level=warn msg=custom_metric_overflow metric=hosts overflow=1 overflow_total=2`,
	})
	if events := h.events(); !strings.Contains(events[len(events)-1], "msg=shutdown_complete") {
		t.Fatalf("the last event is %s", events[len(events)-1])
	}
}

// Without metrics.custom, serve has no custom metric, no support metric and
// no worker.
func TestServeWithoutCustomMetrics(t *testing.T) {
	h := launch(t, baseConfig("allow", "  drain_delay: 0s\n"), Options{})
	grpcAddress, adminAddress := h.addresses()
	if _, err := check(dialGRPC(t, grpcAddress)); err != nil {
		t.Fatal(err)
	}
	for series := range scrape(t, adminAddress) {
		if strings.HasPrefix(series, "tessera_x_") || strings.HasPrefix(series, "tessera_custom_metric_") {
			t.Errorf("%s without metrics.custom", series)
		}
	}
	if n := workerGoroutines(); n != 0 {
		t.Errorf("%d workers without metrics.custom", n)
	}
}

// The workers evaluate the custom metrics while new decisions are made: the
// decision fields and the conditions read the activation on the goroutine of
// the decision, the workers the enrichments that they compute later, and the
// race detector finds no access to an activation from both. Every decision
// is counted, as an overflow or dropped.
func TestServeCustomMetricsConcurrently(t *testing.T) {
	h := launch(t, customMetricsConfig(writeExampleDatabases(t)), Options{})
	grpcAddress, adminAddress := h.addresses()
	conn := dialGRPC(t, grpcAddress)
	agents := []string{firefox, "curl/8.7.1", "Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)"}
	clients := []string{"192.0.2.7", "198.51.100.7", "203.0.113.7", ""}
	const goroutines, each = 8, 50
	var wg sync.WaitGroup
	for g := range goroutines {
		wg.Go(func() {
			for i := range each {
				path := "/"
				if i%2 == 0 {
					path = "/admin"
				}
				checkRequest(t, conn, fmt.Sprintf("h%d.example.com", i%3), path, clients[(g+i)%len(clients)], agents[i%len(agents)])
			}
		})
	}
	wg.Wait()
	var metrics map[string]float64
	waitUntil(t, "every decision in the hosts metric", func() bool {
		metrics = scrape(t, adminAddress)
		var total float64
		for series, v := range metrics {
			if strings.HasPrefix(series, "tessera_x_hosts_total{") {
				total += v
			}
		}
		return total+metrics[`tessera_custom_metric_overflow_total{metric="hosts"}`]+metrics[`tessera_custom_metric_dropped_total`] == goroutines*each
	})
	if metrics[`tessera_custom_metric_series{metric="hosts"}`] != 2 {
		t.Fatalf("series of hosts: %v", metrics[`tessera_custom_metric_series{metric="hosts"}`])
	}
	if err := h.stop(); err != nil {
		t.Fatalf("Run: %v", err)
	}
}
