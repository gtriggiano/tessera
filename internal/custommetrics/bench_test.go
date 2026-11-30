package custommetrics

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/gtriggiano/tessera/internal/engine"
	"github.com/gtriggiano/tessera/internal/request"
)

// benchLabels are the labels of the metrics of the benchmarks, from which
// a metric of n labels takes the first n: reads of the request and of the
// decision, without an enrichment, whose lookup the decision may have made
// already.
var benchLabels = []engine.NamedExpression{
	{Name: "host", Expression: `request.host in ["www.example.com", "shop.example.com"] ? request.host : "other"`},
	{Name: "action", Expression: "decision.action"},
	{Name: "rule", Expression: "decision.rule"},
	{Name: "method", Expression: `request.method in ["GET", "POST"] ? request.method : "other"`},
	{Name: "scheme", Expression: "request.scheme"},
	{Name: "reason", Expression: "decision.reason"},
	{Name: "enforced", Expression: "string(decision.enforced)"},
	{Name: "area", Expression: `request.path.startsWith("/admin") ? "admin" : "site"`},
	{Name: "section", Expression: `request.path.startsWith("/catalog/") ? "catalog" : "other"`},
	{Name: "site", Expression: `request.host.endsWith(".example.com") ? "example" : "other"`},
}

// benchRequest returns the request i of the benchmarks: one of four hosts
// and two methods, with the headers of a browser, 750 bytes in all.
func benchRequest(i int) *request.Request {
	return &request.Request{
		Method: []string{"GET", "POST"}[i%2], Scheme: "https",
		Host: []string{"www.example.com", "shop.example.com", "api.example.com", "cdn.example.com"}[i%4],
		Path: fmt.Sprintf("/catalog/items/%d", i), Query: fmt.Sprintf("page=%d", i%7), ID: fmt.Sprintf("req-%08d", i),
		Headers: map[string]string{
			"user-agent":                     "Mozilla/5.0 (Macintosh; Intel Mac OS X 14_5) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.5 Safari/605.1.15",
			"accept":                         "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8",
			"accept-language":                "en-US,en;q=0.9,it;q=0.8",
			"accept-encoding":                "gzip, deflate, br",
			"cookie":                         "session=" + strings.Repeat("a", 120) + "; theme=dark",
			"referer":                        "https://www.example.com/catalog",
			"x-request-id":                   fmt.Sprintf("req-%08d", i),
			"x-forwarded-for":                "192.0.2.7",
			"x-envoy-expected-rq-timeout-ms": "15000",
		},
	}
}

// benchMetrics returns an engine with one metric of the first labels of
// benchLabels, and its custom metrics, without workers, whose queue holds
// maxJobs decisions of any size.
func benchMetrics(b *testing.B, labels, maxJobs int) (*engine.Engine, *Metrics) {
	b.Helper()
	e := newEngine(b, engine.Metric{Name: "bench", When: "true", Labels: benchLabels[:labels]})
	m, err := New(Options{Engine: e, Metrics: describe(e, 100_000), workers: -1, maxJobs: maxJobs, maxBytes: 1 << 40})
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(m.Stop)
	return e, m
}

// benchDecisions returns the decisions of n requests.
func benchDecisions(e *engine.Engine, n int) ([]engine.Decision, []*request.Request) {
	decisions, requests := make([]engine.Decision, n), make([]*request.Request, n)
	for i := range n {
		requests[i] = benchRequest(i)
		decisions[i] = e.Decide(requests[i])
	}
	return decisions, requests
}

// drain empties the queue of m, as the workers would.
func drain(m *Metrics) {
	for {
		select {
		case j := <-m.queue:
			m.queued.Add(-j.bytes)
		default:
			return
		}
	}
}

// BenchmarkEnqueue measures what the custom metrics add to the path of a
// decision: the hand-over of the decision to the workers, with the size of
// its request. The queue is bounded by its decisions only. queued puts each
// decision in a queue that has room, which the benchmark empties with its
// timer stopped; dropped finds the queue full;
// parallel enqueues from GOMAXPROCS goroutines while as many others empty the
// queue without counting, and reports the share of the decisions dropped,
// dropped-%.
func BenchmarkEnqueue(b *testing.B) {
	b.Run("queued", func(b *testing.B) {
		e, m := benchMetrics(b, 4, MaxJobs)
		decisions, requests := benchDecisions(e, 1024)
		i := 0
		for b.Loop() {
			if len(m.queue) == cap(m.queue) {
				b.StopTimer()
				drain(m)
				b.StartTimer()
			}
			m.Enqueue(decisions[i%len(decisions)], requests[i%len(requests)])
			i++
		}
		if m.dropped.Load() != 0 {
			b.Fatalf("%d decisions dropped", m.dropped.Load())
		}
	})
	b.Run("dropped", func(b *testing.B) {
		e, m := benchMetrics(b, 4, 1)
		decisions, requests := benchDecisions(e, 1024)
		m.Enqueue(decisions[0], requests[0])
		i := 0
		for b.Loop() {
			m.Enqueue(decisions[i%len(decisions)], requests[i%len(requests)])
			i++
		}
		if m.dropped.Load() < uint64(i) {
			b.Fatalf("%d decisions dropped of %d", m.dropped.Load(), i)
		}
	})
	b.Run("parallel", func(b *testing.B) {
		e, m := benchMetrics(b, 4, MaxJobs)
		decisions, requests := benchDecisions(e, 1024)
		stop := make(chan struct{})
		var drained atomic.Int64
		for range runtime.GOMAXPROCS(0) {
			go func() {
				for {
					select {
					case <-stop:
						return
					case j := <-m.queue:
						m.queued.Add(-j.bytes)
						drained.Add(1)
					}
				}
			}()
		}
		var next atomic.Int64
		b.ResetTimer()
		b.RunParallel(func(pb *testing.PB) {
			i := int(next.Add(1)) * 7919
			for pb.Next() {
				m.Enqueue(decisions[i%len(decisions)], requests[i%len(requests)])
				i++
			}
		})
		b.StopTimer()
		close(stop)
		b.ReportMetric(100*float64(m.dropped.Load())/float64(b.N), "dropped-%")
	})
}

// BenchmarkCount measures the work of a worker for one metric of 1, 5 and 10
// labels: the evaluation of its labels for a decision, with the outcome of
// the decision, the key of the series and the increment of an existing
// series.
func BenchmarkCount(b *testing.B) {
	for _, labels := range []int{1, 5, 10} {
		b.Run(fmt.Sprintf("labels=%d", labels), func(b *testing.B) {
			e, m := benchMetrics(b, labels, MaxJobs)
			decisions, _ := benchDecisions(e, 1024)
			values, key := make([]string, 0, labels), []byte(nil)
			for i := range decisions {
				values, key = m.count(&decisions[i], values, key)
			}
			i := 0
			for b.Loop() {
				values, key = m.count(&decisions[i%len(decisions)], values, key)
				i++
			}
			if m.metrics[0].overflow.Load() != 0 || m.metrics[0].series.count.Load() == 0 {
				b.Fatalf("%d series, %d overflows", m.metrics[0].series.count.Load(), m.metrics[0].overflow.Load())
			}
		})
	}
}

// fill gives the series s n series of labels values of size bytes each, all
// different.
func fill(s *series, n, labels, size int) {
	values := make([]string, labels)
	var key []byte
	for i := range n {
		for l := range values {
			v := fmt.Sprintf("%0*d", size, i*labels+l)
			values[l] = v[len(v)-size:]
		}
		key = appendKey(key[:0], values)
		if !s.add(key) {
			panic("full")
		}
	}
}

// fillShared gives the series s n series of four labels whose values repeat,
// as those of a metric by action, country, host and rule: 2 actions, 250
// countries, 20 hosts and up to 10 rules.
func fillShared(s *series, n int) {
	var key []byte
	for i := range n {
		values := []string{
			[]string{"allow", "deny"}[i%2],
			fmt.Sprintf("C%03d", (i/2)%250),
			fmt.Sprintf("h%02d.example.com", (i/500)%20),
			fmt.Sprintf("rule-%d", i/10_000),
		}
		key = appendKey(key[:0], values)
		if !s.add(key) {
			panic("full")
		}
	}
}

// counting is a response that counts the bytes of its body.
type counting struct {
	header http.Header
	status int
	n      int
}

func (c *counting) Header() http.Header { return c.header }

func (c *counting) WriteHeader(status int) { c.status = status }

func (c *counting) Write(p []byte) (int, error) {
	c.n += len(p)
	return len(p), nil
}

// BenchmarkScrape measures a scrape of /metrics in the text format, without
// compression, with a custom metric of 10,000 and of 100,000 series of four
// labels: shared, values that repeat across the series, as fillShared gives
// them; distinct, values of 12 bytes that no two series share. It reports per
// series the time, ns/series, the bytes allocated, B/series, and the
// allocations, allocs/series, and the bytes of the exposition, B/scrape.
func BenchmarkScrape(b *testing.B) {
	for _, c := range []struct {
		values string
		n      int
	}{{"shared", 10_000}, {"shared", 100_000}, {"distinct", 10_000}, {"distinct", 100_000}} {
		b.Run(fmt.Sprintf("values=%s/series=%d", c.values, c.n), func(b *testing.B) {
			n := c.n
			e := newEngine(b, engine.Metric{Name: "bench", When: "true", Labels: benchLabels[:4]})
			m, err := New(Options{Engine: e, Metrics: describe(e, n), workers: -1})
			if err != nil {
				b.Fatal(err)
			}
			b.Cleanup(m.Stop)
			if c.values == "shared" {
				fillShared(&m.metrics[0].series, n)
			} else {
				fill(&m.metrics[0].series, n, 4, 12)
			}
			reg := prometheus.NewRegistry()
			reg.MustRegister(m)
			handler := promhttp.HandlerFor(reg, promhttp.HandlerOpts{})
			req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
			var w *counting
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			for b.Loop() {
				w = &counting{header: http.Header{}}
				handler.ServeHTTP(w, req)
			}
			runtime.ReadMemStats(&after)
			if w.status > http.StatusOK || w.n == 0 {
				b.Fatalf("status %d, %d bytes", w.status, w.n)
			}
			series := float64(b.N * n)
			b.ReportMetric(float64(b.Elapsed().Nanoseconds())/series, "ns/series")
			b.ReportMetric(float64(after.TotalAlloc-before.TotalAlloc)/series, "B/series")
			b.ReportMetric(float64(after.Mallocs-before.Mallocs)/series, "allocs/series")
			b.ReportMetric(float64(w.n), "B/scrape")
		})
	}
}

// liveHeap returns the bytes of the heap held by reachable objects, measured
// after a garbage collection, as the benchmarks of internal/sets do.
func liveHeap() uint64 {
	var m runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&m)
	return m.HeapAlloc
}

// BenchmarkSeriesMemory measures the heap that the series of a metric hold:
// 100,000 series of five labels of 12 bytes, and of ten labels of 128
// bytes, the most labels and the longest value. ns/op is the time to create them, heap-B/series
// the heap of each series, values included, and heap-MB the heap of all.
func BenchmarkSeriesMemory(b *testing.B) {
	const n = 100_000
	for _, c := range []struct{ labels, size int }{{5, 12}, {10, 128}} {
		b.Run(fmt.Sprintf("labels=%d/bytes=%d", c.labels, c.size), func(b *testing.B) {
			base := liveHeap()
			var s *series
			for b.Loop() {
				s = &series{}
				s.init(n)
				fill(s, n, c.labels, c.size)
			}
			held := liveHeap() - base
			runtime.KeepAlive(s)
			b.ReportMetric(float64(held)/n, "heap-B/series")
			b.ReportMetric(float64(held)/1e6, "heap-MB")
		})
	}
}

// BenchmarkJobMemory measures the heap that a queue of decisions holds, the
// requests and the activations of the decisions included, and compares it
// with the size that the bound of the queue counts: heap-B/job against
// size-B/job, for the jobs of TestJobBytesBoundTheHeap: browser, nine
// headers of a browser; many-headers, 1000 headers of 8 bytes; long-path, a
// path of 4000 bytes, which sixteen upstream headers copy. The queue itself,
// allocated once, is not part of heap-B/job.
func BenchmarkJobMemory(b *testing.B) {
	for _, c := range []struct {
		kind string
		jobs int
	}{{"browser", MaxJobs}, {"many-headers", 256}, {"long-path", MaxJobs}} {
		b.Run(c.kind, func(b *testing.B) {
			e := jobEngine(b, c.kind)
			var heap, size float64
			for b.Loop() {
				heap, size = heldPerJob(b, e, c.kind, c.jobs)
			}
			b.ReportMetric(heap, "heap-B/job")
			b.ReportMetric(size, "size-B/job")
		})
	}
}
