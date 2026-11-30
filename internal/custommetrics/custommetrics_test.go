package custommetrics

import (
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	dto "github.com/prometheus/client_model/go"
	"google.golang.org/protobuf/proto"

	"github.com/gtriggiano/tessera/internal/engine"
	"github.com/gtriggiano/tessera/internal/expr"
	"github.com/gtriggiano/tessera/internal/request"
)

// newEngine returns an engine that denies the paths under /admin and allows
// the others, with metrics.
func newEngine(t testing.TB, metrics ...engine.Metric) *engine.Engine {
	t.Helper()
	e, err := engine.New(engine.Policy{DefaultAction: engine.Allow, Rules: []engine.Rule{
		{Name: "admin", When: `request.path.startsWith("/admin")`, Action: engine.Deny},
	}, Metrics: metrics}, engine.Options{})
	if err != nil {
		t.Fatal(err)
	}
	return e
}

// describe describes the metrics of e, with maxSeries for each, in order.
func describe(e *engine.Engine, maxSeries ...int) []Metric {
	var out []Metric
	for i, in := range e.Metrics() {
		out = append(out, Metric{Name: in.Name, FQName: "tessera_x_" + in.Name + "_total", Help: "Help of " + in.Name + ".", MaxSeries: maxSeries[i]})
	}
	return out
}

// reports records the overflows and the drops.
type reports struct {
	mu        sync.Mutex
	overflows map[string]int
	dropped   atomic.Int64
}

func (r *reports) CustomMetricOverflow(metric string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.overflows == nil {
		r.overflows = map[string]int{}
	}
	r.overflows[metric]++
}

func (r *reports) CustomMetricsDropped() { r.dropped.Add(1) }

// counter counts the decisions that the workers have counted.
type counter struct{ done chan struct{} }

func newCounter(n int) *counter { return &counter{done: make(chan struct{}, n)} }

func (c *counter) count() { c.done <- struct{}{} }

// wait waits until the workers have counted n decisions.
func (c *counter) wait(t *testing.T, n int) {
	t.Helper()
	timeout := time.After(10 * time.Second)
	for i := range n {
		select {
		case <-c.done:
		case <-timeout:
			t.Fatalf("the workers counted %d decisions of %d", i, n)
		}
	}
}

func req(host, path string, headers map[string]string) *request.Request {
	if headers == nil {
		headers = map[string]string{}
	}
	return &request.Request{Method: "GET", Host: host, Path: path, Scheme: "https", Headers: headers}
}

// enqueue decides r with e, and hands the decision over to m.
func enqueue(e *engine.Engine, m *Metrics, r *request.Request) {
	m.Enqueue(e.Decide(r), r)
}

// gather collects m in a registry that checks every metric against its
// description, and returns the families by name.
func gather(t *testing.T, m *Metrics) map[string]*dto.MetricFamily {
	t.Helper()
	reg := prometheus.NewPedanticRegistry()
	if err := reg.Register(m); err != nil {
		t.Fatal(err)
	}
	families, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]*dto.MetricFamily{}
	for _, f := range families {
		out[f.GetName()] = f
	}
	return out
}

// values returns the value of each series of f, by its labels written as
// name=value pairs in the order of the names.
func values(f *dto.MetricFamily) map[string]float64 {
	out := map[string]float64{}
	for _, s := range f.GetMetric() {
		var labels []string
		for _, l := range s.GetLabel() {
			labels = append(labels, l.GetName()+"="+l.GetValue())
		}
		v := s.GetCounter().GetValue()
		if s.GetGauge() != nil {
			v = s.GetGauge().GetValue()
		}
		out[strings.Join(labels, ",")] = v
	}
	return out
}

func sum(f *dto.MetricFamily) float64 {
	var total float64
	for _, v := range values(f) {
		total += v
	}
	return total
}

func newMetrics(t *testing.T, o Options) *Metrics {
	t.Helper()
	m, err := New(o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Stop)
	return m
}

// The workers count every decision in the series of the values of its
// labels, with the outcome of the decision; a label that fails or gives an
// empty string has the value -, and only the failure is counted; a metric
// counts only the decisions that its condition selects; a decision of no
// engine is not counted. The support metrics have every series from the
// start.
func TestCount(t *testing.T) {
	e := newEngine(t,
		engine.Metric{Name: "hosts", When: "true", Labels: []engine.NamedExpression{{Name: "host", Expression: "request.host"}, {Name: "action", Expression: "decision.action"}}},
		engine.Metric{Name: "denials", When: `decision.action == "deny"`, Labels: []engine.NamedExpression{{Name: "rule", Expression: "decision.rule"}, {Name: "tag", Expression: `request.headers["x-tag"]`}}},
	)
	done, r := newCounter(16), &reports{}
	m := newMetrics(t, Options{Engine: e, Metrics: describe(e, 100, 10), Reports: r, counted: done.count})

	families := gather(t, m)
	wantZero := map[string]map[string]float64{
		"tessera_custom_metric_series":         {"metric=denials": 0, "metric=hosts": 0},
		"tessera_custom_metric_overflow_total": {"metric=denials": 0, "metric=hosts": 0},
		"tessera_custom_metric_dropped_total":  {"": 0},
	}
	errorSeries := map[string]float64{}
	for _, metricExpression := range []string{"denials,when", "denials,labels.rule", "denials,labels.tag", "hosts,labels.action", "hosts,labels.host"} {
		metric, expression, _ := strings.Cut(metricExpression, ",")
		for _, c := range expr.Causes {
			errorSeries["cause="+string(c)+",expression="+expression+",metric="+metric] = 0
		}
	}
	wantZero["tessera_custom_metric_errors_total"] = errorSeries
	for name, want := range wantZero {
		if got := values(families[name]); !maps.Equal(got, want) {
			t.Errorf("%s at startup: %v\nwant %v", name, got, want)
		}
	}
	for _, name := range []string{"tessera_x_hosts_total", "tessera_x_denials_total"} {
		if f, ok := families[name]; ok {
			t.Errorf("%s has series before any decision: %v", name, f)
		}
	}

	enqueue(e, m, req("www.example.com", "/", nil))
	enqueue(e, m, req("www.example.com", "/", nil))
	enqueue(e, m, req("shop.example.com", "/admin/users", map[string]string{"x-tag": "beta"}))
	enqueue(e, m, req("shop.example.com", "/admin/users", map[string]string{"x-tag": ""}))
	enqueue(e, m, req("", "/admin", nil))
	// A decision of no engine has no activation.
	m.Enqueue(engine.Decision{Action: engine.Allow, Rule: "default"}, req("www.example.com", "/", nil))
	done.wait(t, 6)

	families = gather(t, m)
	for name, want := range map[string]map[string]float64{
		"tessera_x_hosts_total": {
			"action=allow,host=www.example.com": 2,
			"action=deny,host=shop.example.com": 2,
			"action=deny,host=-":                1,
		},
		"tessera_x_denials_total": {
			"rule=admin,tag=beta": 1,
			"rule=admin,tag=-":    2,
		},
		"tessera_custom_metric_series": {"metric=denials": 2, "metric=hosts": 3},
	} {
		if got := values(families[name]); !maps.Equal(got, want) {
			t.Errorf("%s: %v\nwant %v", name, got, want)
		}
	}
	errs := values(families["tessera_custom_metric_errors_total"])
	if got := errs["cause=expression,expression=labels.tag,metric=denials"]; got != 1 {
		t.Errorf("errors of labels.tag: %v, want 1: an empty string is no failure", got)
	}
	if got := sum(families["tessera_custom_metric_errors_total"]); got != 1 {
		t.Errorf("errors: %v", errs)
	}
	if f := families["tessera_x_hosts_total"]; f.GetHelp() != "Help of hosts." || f.GetType() != dto.MetricType_COUNTER {
		t.Errorf("tessera_x_hosts_total: help %q, type %v", f.GetHelp(), f.GetType())
	}
	if r.dropped.Load() != 0 || len(r.overflows) != 0 {
		t.Errorf("reports: %d dropped, overflows %v", r.dropped.Load(), r.overflows)
	}
}

// A condition that cannot be evaluated leaves the decision out of the metric,
// and is counted with its cause; one that is false is not counted.
func TestIndeterminateCondition(t *testing.T) {
	e := newEngine(t, engine.Metric{Name: "flagged", When: `request.headers["x-flag"] == "on"`, Labels: []engine.NamedExpression{{Name: "host", Expression: "request.host"}}})
	done := newCounter(4)
	m := newMetrics(t, Options{Engine: e, Metrics: describe(e, 10), counted: done.count})
	enqueue(e, m, req("www.example.com", "/", map[string]string{"x-flag": "on"}))
	enqueue(e, m, req("www.example.com", "/", map[string]string{"x-flag": "off"}))
	enqueue(e, m, req("www.example.com", "/", nil))
	done.wait(t, 3)
	families := gather(t, m)
	if got := values(families["tessera_x_flagged_total"]); !maps.Equal(got, map[string]float64{"host=www.example.com": 1}) {
		t.Errorf("series: %v", got)
	}
	errs := values(families["tessera_custom_metric_errors_total"])
	if errs["cause=expression,expression=when,metric=flagged"] != 1 || sum(families["tessera_custom_metric_errors_total"]) != 1 {
		t.Errorf("errors: %v", errs)
	}
}

// The values of the labels reach the exposition as they are, whatever bytes
// they hold, and two lists of values that join into the same text are two
// series.
func TestLabelValues(t *testing.T) {
	e := newEngine(t, engine.Metric{Name: "pairs", When: "true", Labels: []engine.NamedExpression{
		{Name: "a", Expression: `request.headers["x-a"]`}, {Name: "b", Expression: `request.headers["x-b"]`},
	}})
	done := newCounter(8)
	m := newMetrics(t, Options{Engine: e, Metrics: describe(e, 10), counted: done.count})
	pairs := [][2]string{{"a", "bc"}, {"ab", "c"}, {"\x00", "\x01\x00"}, {"\"\\\n", "é,="}, {strings.Repeat("x", 128), "y"}}
	for _, p := range pairs {
		enqueue(e, m, req("www.example.com", "/", map[string]string{"x-a": p[0], "x-b": p[1]}))
	}
	done.wait(t, len(pairs))
	got := values(gather(t, m)["tessera_x_pairs_total"])
	want := map[string]float64{}
	for _, p := range pairs {
		want["a="+p[0]+",b="+p[1]] = 1
	}
	if !maps.Equal(got, want) {
		t.Errorf("series: %q\nwant %q", slices.Sorted(maps.Keys(got)), slices.Sorted(maps.Keys(want)))
	}
}

// No interleaving of the goroutines that add series gives a metric more than
// its ceiling, and an existing series keeps counting once the metric is full.
func TestCeilingUnderConcurrency(t *testing.T) {
	const limit, goroutines, keys = 1000, 32, 200
	var s series
	s.init(limit)
	var added, refused atomic.Int64
	var wg sync.WaitGroup
	for g := range goroutines {
		wg.Go(func() {
			// Each key is shared by two goroutines.
			for k := range keys {
				key := appendKey(nil, []string{fmt.Sprint(g / 2), fmt.Sprint(k)})
				if s.add(key) {
					added.Add(1)
				} else {
					refused.Add(1)
				}
			}
		})
	}
	wg.Wait()
	var total uint64
	n := 0
	for i := range s.shard {
		for _, c := range s.shard[i].counters {
			total += c.Load()
			n++
		}
	}
	if s.count.Load() != limit || n != limit {
		t.Fatalf("%d series counted, %d in the maps, want %d", s.count.Load(), n, limit)
	}
	if added.Load()+refused.Load() != goroutines*keys || uint64(added.Load()) != total {
		t.Fatalf("%d added, %d refused, %d in the counters", added.Load(), refused.Load(), total)
	}
	for key := range s.shard[0].counters {
		if !s.add([]byte(key)) {
			t.Fatal("a series of a full metric stopped counting")
		}
		break
	}
	if s.add(appendKey(nil, []string{"new", "series"})) {
		t.Fatal("a full metric took a new series")
	}
}

// Through the workers, a metric holds exactly max_series series however many
// workers create them at once; the decisions of the other combinations are
// overflows, reported for their metric.
func TestCeilingThroughTheWorkers(t *testing.T) {
	const limit, hosts = 50, 1000
	e := newEngine(t, engine.Metric{Name: "hosts", When: "true", Labels: []engine.NamedExpression{{Name: "host", Expression: "request.host"}}})
	done, r := newCounter(2*hosts), &reports{}
	m := newMetrics(t, Options{Engine: e, Metrics: describe(e, limit), Reports: r, counted: done.count, workers: 8})
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Go(func() {
			for h := g; h < hosts; h += 8 {
				// Twice each host: an existing series counts again.
				enqueue(e, m, req(fmt.Sprintf("h%d.example.com", h), "/", nil))
				enqueue(e, m, req(fmt.Sprintf("h%d.example.com", h), "/", nil))
			}
		})
	}
	wg.Wait()
	dropped := int(sum(gather(t, m)["tessera_custom_metric_dropped_total"]))
	done.wait(t, 2*hosts-dropped)
	families := gather(t, m)
	series := values(families["tessera_x_hosts_total"])
	overflow := sum(families["tessera_custom_metric_overflow_total"])
	if len(series) != limit || values(families["tessera_custom_metric_series"])["metric=hosts"] != limit {
		t.Fatalf("%d series, gauge %v, want %d", len(series), values(families["tessera_custom_metric_series"]), limit)
	}
	if got := sum(families["tessera_x_hosts_total"]) + overflow; int(got) != 2*hosts-dropped {
		t.Fatalf("%v counted and overflows, %d dropped of %d", got, dropped, 2*hosts)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if float64(r.overflows["hosts"]) != overflow || overflow == 0 {
		t.Fatalf("overflows reported %v, counted %v", r.overflows, overflow)
	}
}

// For each metric, the series counted, the overflows and the decisions that
// its condition leaves out, false or indeterminate, add up to the decisions
// less those dropped, whatever the queue drops.
func TestInvariant(t *testing.T) {
	const decisions = 4000
	e := newEngine(t,
		// Counted when x-when is yes, left out when it is no, and
		// indeterminate without it.
		engine.Metric{Name: "selected", When: `request.headers["x-when"] == "yes"`, Labels: []engine.NamedExpression{{Name: "host", Expression: "request.host"}}},
		// Every decision, by the value of x-when: the decisions that the
		// condition of selected found false are its series no.
		engine.Metric{Name: "every", When: "true", Labels: []engine.NamedExpression{{Name: "when", Expression: `request.headers["x-when"]`}}},
	)
	done, r := newCounter(decisions), &reports{}
	m := newMetrics(t, Options{Engine: e, Metrics: describe(e, 5, 10), Reports: r, counted: done.count, workers: 2, maxJobs: 16})
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Go(func() {
			for i := g; i < decisions; i += 8 {
				headers := map[string]string{}
				switch i % 3 {
				case 0:
					headers["x-when"] = "yes"
				case 1:
					headers["x-when"] = "no"
				}
				enqueue(e, m, req(fmt.Sprintf("h%d.example.com", i%20), "/", headers))
			}
		})
	}
	wg.Wait()
	families := gather(t, m)
	dropped := sum(families["tessera_custom_metric_dropped_total"])
	done.wait(t, decisions-int(dropped))
	families = gather(t, m)
	overflow := values(families["tessera_custom_metric_overflow_total"])
	errs := values(families["tessera_custom_metric_errors_total"])
	var whenErrors float64
	for _, c := range expr.Causes {
		whenErrors += errs["cause="+string(c)+",expression=when,metric=selected"]
	}
	every := values(families["tessera_x_every_total"])
	selected := sum(families["tessera_x_selected_total"]) + overflow["metric=selected"] + whenErrors + every["when=no"]
	if selected != decisions-dropped {
		t.Errorf("selected: %v counted, overflows, indeterminate and false, want %v decisions less %v dropped", selected, decisions, dropped)
	}
	if got := sum(families["tessera_x_every_total"]) + overflow["metric=every"]; got != decisions-dropped {
		t.Errorf("every: %v counted and overflows, want %v decisions less %v dropped", got, decisions, dropped)
	}
	if overflow["metric=selected"] == 0 || whenErrors == 0 || every["when=no"] == 0 {
		t.Errorf("a term of the invariant is zero: overflows %v, indeterminate %v, false %v", overflow, whenErrors, every["when=no"])
	}
	if float64(r.dropped.Load()) != dropped {
		t.Errorf("drops reported %d, counted %v", r.dropped.Load(), dropped)
	}
}

// returnsAtOnce fails when f does not return within a second.
func returnsAtOnce(t *testing.T, what string, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		f()
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatalf("%s blocks", what)
	}
}

// A full queue drops the decision and counts it, and never blocks; so does a
// decision whose request would pass the bytes of the queue.
func TestFullQueue(t *testing.T) {
	e := newEngine(t, engine.Metric{Name: "hosts", When: "true", Labels: []engine.NamedExpression{{Name: "host", Expression: "request.host"}}})
	small := req("www.example.com", "/", nil)
	r := &reports{}
	// No worker takes the jobs.
	m := newMetrics(t, Options{Engine: e, Metrics: describe(e, 10), Reports: r, workers: -1, maxJobs: 4, maxBytes: 4 * jobBytes(small)})
	returnsAtOnce(t, "Enqueue on a full queue", func() {
		for range 10 {
			enqueue(e, m, small)
		}
	})
	if got := sum(gather(t, m)["tessera_custom_metric_dropped_total"]); got != 6 || r.dropped.Load() != 6 {
		t.Fatalf("dropped %v, reported %d, want 6", got, r.dropped.Load())
	}

	// Room for 4 jobs, and bytes for 2 of these.
	large := req("www.example.com", "/", map[string]string{"x-large": strings.Repeat("a", int(2*jobBytes(small)))})
	m = newMetrics(t, Options{Engine: e, Metrics: describe(e, 10), Reports: r, workers: -1, maxJobs: 4, maxBytes: 3 * jobBytes(small)})
	enqueue(e, m, small)
	enqueue(e, m, large)
	enqueue(e, m, small)
	enqueue(e, m, small)
	if got := sum(gather(t, m)["tessera_custom_metric_dropped_total"]); got != 1 || len(m.queue) != 3 {
		t.Fatalf("dropped %v, %d queued, want 1 and 3", got, len(m.queue))
	}
}

// workerGoroutines counts the goroutines of the workers.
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

// waitUntil waits until cond holds, and fails after 10 seconds.
func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// Stop stops every worker and discards the queued decisions, which are
// neither counted nor dropped; Enqueue does nothing afterwards, and Stop can
// be called again.
func TestStop(t *testing.T) {
	e := newEngine(t, engine.Metric{Name: "hosts", When: "true", Labels: []engine.NamedExpression{{Name: "host", Expression: "request.host"}}})
	// The queued decisions, which no worker takes, are discarded.
	m, err := New(Options{Engine: e, Metrics: describe(e, 10), workers: -1})
	if err != nil {
		t.Fatal(err)
	}
	for range 100 {
		enqueue(e, m, req("www.example.com", "/", nil))
	}
	returnsAtOnce(t, "Stop", m.Stop)
	families := gather(t, m)
	if len(m.queue) != 0 || m.queued.Load() != 0 || len(families["tessera_x_hosts_total"].GetMetric()) != 0 || sum(families["tessera_custom_metric_dropped_total"]) != 0 {
		t.Fatalf("after Stop: %d jobs and %d bytes queued, families %v", len(m.queue), m.queued.Load(), families)
	}
	returnsAtOnce(t, "Enqueue after Stop", func() {
		for range 10 {
			enqueue(e, m, req("www.example.com", "/", nil))
		}
	})
	if len(m.queue) != 0 || sum(gather(t, m)["tessera_custom_metric_dropped_total"]) != 0 {
		t.Fatalf("Enqueue after Stop: %d queued", len(m.queue))
	}
	m.Stop()
	var none *Metrics
	none.Stop()

	// Every worker returns, busy or not.
	m, err = New(Options{Engine: e, Metrics: describe(e, 10), workers: 8})
	if err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the workers to start", func() bool { return workerGoroutines() == 8 })
	for range 1000 {
		enqueue(e, m, req("www.example.com", "/", nil))
	}
	returnsAtOnce(t, "Stop", m.Stop)
	waitUntil(t, "the workers to return", func() bool { return workerGoroutines() == 0 })
}

// Enqueue and Stop can run at once (run with -race): Stop and every Enqueue
// return, the workers too, and only a call to Enqueue in flight when Stop
// began can leave its decision in the queue.
func TestEnqueueDuringStop(t *testing.T) {
	e := newEngine(t, engine.Metric{Name: "hosts", When: "true", Labels: []engine.NamedExpression{{Name: "host", Expression: "request.host"}}})
	const producers = 4
	for range 20 {
		m, err := New(Options{Engine: e, Metrics: describe(e, 10), workers: 2, maxJobs: 16})
		if err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		start := make(chan struct{})
		for p := range producers {
			wg.Go(func() {
				<-start
				for i := range 200 {
					enqueue(e, m, req(fmt.Sprintf("h%d.example.com", (p+i)%3), "/", nil))
				}
			})
		}
		close(start)
		returnsAtOnce(t, "Stop during Enqueue", m.Stop)
		returnsAtOnce(t, "Enqueue during Stop", wg.Wait)
		if n := len(m.queue); n > producers {
			t.Fatalf("%d decisions left in the queue after Stop, more than the %d calls in flight", n, producers)
		}
	}
	waitUntil(t, "the workers to return", func() bool { return workerGoroutines() == 0 })
}

// A failure of a worker outside the evaluation of an expression is recovered
// and reported without a rule; the worker goes on counting.
func TestWorkerPanic(t *testing.T) {
	e := newEngine(t, engine.Metric{Name: "hosts", When: "true", Labels: []engine.NamedExpression{{Name: "host", Expression: "request.host"}}})
	done := newCounter(4)
	panics := make(chan *expr.Panic, 4)
	m := newMetrics(t, Options{Engine: e, Metrics: describe(e, 10), counted: done.count, workers: -1, OnPanic: func(p *expr.Panic) { panics <- p }})
	// A new series panics.
	for i := range m.metrics[0].series.shard {
		m.metrics[0].series.shard[i].counters = nil
	}
	m.workers.Add(1)
	go m.work()
	enqueue(e, m, req("www.example.com", "/", nil))
	done.wait(t, 1)
	select {
	case p := <-panics:
		if p.Rule != "" || len(p.Stack) == 0 {
			t.Errorf("reported %+v", p)
		}
	default:
		t.Fatal("no panic reported")
	}
	for i := range m.metrics[0].series.shard {
		sh := &m.metrics[0].series.shard[i]
		sh.mu.Lock()
		sh.counters = map[string]*atomic.Uint64{}
		sh.mu.Unlock()
	}
	enqueue(e, m, req("www.example.com", "/", nil))
	done.wait(t, 1)
	if got := values(gather(t, m)["tessera_x_hosts_total"]); !maps.Equal(got, map[string]float64{"host=www.example.com": 1}) {
		t.Fatalf("series after the panic: %v", got)
	}
}

// New fails when the metrics do not describe those of the engine.
func TestNewChecksTheMetrics(t *testing.T) {
	e := newEngine(t, engine.Metric{Name: "hosts", When: "true", Labels: []engine.NamedExpression{{Name: "host", Expression: "request.host"}}})
	for name, o := range map[string]Options{
		"no engine":         {Metrics: describe(e, 10)},
		"no metric":         {Engine: newEngine(t)},
		"another metric":    {Engine: e, Metrics: []Metric{{Name: "other", FQName: "tessera_x_other_total", MaxSeries: 10}}},
		"too many metrics":  {Engine: e, Metrics: append(describe(e, 10), describe(e, 10)...)},
		"no series allowed": {Engine: e, Metrics: describe(e, 0)},
	} {
		if m, err := New(o); err == nil {
			m.Stop()
			t.Errorf("%s: no error", name)
		}
	}
}

// jobRequest returns the request i of a kind of jobs, built as the adapter
// of Envoy builds it, from strings of their own, as a message of Envoy gives
// them: browser, the headers of a browser; many-headers, many headers of a
// few bytes; or long-path, the headers of a browser and a path of 4000 bytes.
func jobRequest(kind string, i int) *request.Request {
	headers := map[string]string{}
	path := fmt.Sprintf("/catalog/items/%d", i)
	switch kind {
	case "many-headers":
		for h := range 1000 {
			headers[fmt.Sprintf("x-h%04d", h)] = fmt.Sprint(h % 10)
		}
	default:
		for name, value := range benchRequest(i).Headers {
			headers[strings.Clone(name)] = strings.Clone(value)
		}
		if kind == "long-path" {
			path = fmt.Sprintf("/%s%08d", strings.Repeat("p", 3991), i)
		}
	}
	return request.Normalize(request.Raw{Method: "GET", Host: fmt.Sprintf("h%d.example.com", i%4), Path: path, Scheme: "https", Headers: headers})
}

// jobEngine returns the engine of a kind of jobs: for long-path, sixteen
// upstream headers that copy the path, each a new string of 4001 bytes,
// which fits an upstream header.
func jobEngine(t testing.TB, kind string) *engine.Engine {
	t.Helper()
	p := engine.Policy{DefaultAction: engine.Allow, Metrics: []engine.Metric{{Name: "hosts", When: "true", Labels: []engine.NamedExpression{{Name: "host", Expression: "request.host"}}}}}
	if kind == "long-path" {
		for h := range 16 {
			p.UpstreamHeaders = append(p.UpstreamHeaders, engine.NamedExpression{Name: fmt.Sprintf("x-path-%02d", h), Expression: fmt.Sprintf("request.path + %q", fmt.Sprint(h))})
		}
	}
	e, err := engine.New(p, engine.Options{})
	if err != nil {
		t.Fatal(err)
	}
	return e
}

// heldPerJob queues n jobs of kind, decided by e, without workers, and
// returns the heap that each holds, measured after a garbage collection,
// and the size that the bound of the queue counts for each.
func heldPerJob(t testing.TB, e *engine.Engine, kind string, n int) (heap, size float64) {
	t.Helper()
	m, err := New(Options{Engine: e, Metrics: describe(e, 100), workers: -1, maxJobs: n, maxBytes: 1 << 40})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Stop()
	base := liveHeap()
	for i := range n {
		r := jobRequest(kind, i)
		d := e.Decide(r)
		if kind == "long-path" && (len(d.Upstream) != 16 || len(d.Upstream[0].Value) != 4001) {
			t.Fatalf("upstream headers %d, the first of %d bytes", len(d.Upstream), len(d.Upstream[0].Value))
		}
		m.Enqueue(d, r)
	}
	held := liveHeap() - base
	if len(m.queue) != n {
		t.Fatalf("%d jobs queued of %d", len(m.queue), n)
	}
	return float64(held) / float64(n), float64(m.queued.Load()) / float64(n)
}

// The size that the bound of the queue counts for a job is at least the heap
// that the job holds: with the headers of a browser, with many small
// headers, and with upstream headers as large as the path, which the job
// does not keep.
func TestJobBytesBoundTheHeap(t *testing.T) {
	for kind, n := range map[string]int{"browser": 1024, "many-headers": 128, "long-path": 256} {
		heap, size := heldPerJob(t, jobEngine(t, kind), kind, n)
		t.Logf("%s: %.0f heap bytes, %.0f counted, per job", kind, heap, size)
		if heap > size {
			t.Errorf("%s: a job holds %.0f bytes of heap, and the queue counts %.0f", kind, heap, size)
		}
	}
}

// constSeries collects the series of the custom metrics of m as constant
// metrics of client_golang, as tessera did before it had a metric type of
// its own: the reference of the exposition.
type constSeries struct{ m *Metrics }

func (c constSeries) Describe(ch chan<- *prometheus.Desc) {
	for i := range c.m.metrics {
		ch <- c.m.metrics[i].desc
	}
}

func (c constSeries) Collect(ch chan<- prometheus.Metric) {
	for i := range c.m.metrics {
		mt := &c.m.metrics[i]
		for j := range mt.series.shard {
			sh := &mt.series.shard[j]
			sh.mu.RLock()
			for key, counter := range sh.counters {
				ch <- prometheus.MustNewConstMetric(mt.desc, prometheus.CounterValue, float64(counter.Load()), splitKey(key, make([]string, mt.labels))...)
			}
			sh.mu.RUnlock()
		}
	}
}

// exposition returns what /metrics serves for the collector c, in the text
// format, without the lines of the families whose names do not start with
// prefix.
func exposition(t *testing.T, c prometheus.Collector, prefix string) string {
	t.Helper()
	reg := prometheus.NewPedanticRegistry()
	if err := reg.Register(c); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	promhttp.HandlerFor(reg, promhttp.HandlerOpts{}).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	body, err := io.ReadAll(rec.Body)
	if err != nil || rec.Code != http.StatusOK {
		t.Fatalf("/metrics: %d, %v", rec.Code, err)
	}
	var out strings.Builder
	for line := range strings.Lines(string(body)) {
		name := strings.TrimPrefix(strings.TrimPrefix(line, "# HELP "), "# TYPE ")
		if strings.HasPrefix(name, prefix) {
			out.WriteString(line)
		}
	}
	return out.String()
}

// trickyMetrics returns custom metrics without workers, whose series have
// values that the exposition escapes, values shared by many series, the
// longest value, and a label of 3000 different values, more than a label
// shares the pairs of (see internMinValues).
func trickyMetrics(t *testing.T) *Metrics {
	t.Helper()
	e := newEngine(t,
		engine.Metric{Name: "many", When: "true", Labels: []engine.NamedExpression{
			{Name: "action", Expression: "decision.action"}, {Name: "id", Expression: "request.id"},
		}},
		engine.Metric{Name: "single", When: "true", Labels: []engine.NamedExpression{{Name: "host", Expression: "request.host"}}},
		engine.Metric{Name: "tricky", When: "true", Labels: []engine.NamedExpression{
			{Name: "action", Expression: "decision.action"}, {Name: "host", Expression: "request.host"}, {Name: "value", Expression: "request.path"},
		}},
	)
	m := newMetrics(t, Options{Engine: e, Metrics: describe(e, 10_000, 1000, 1000), workers: -1})
	for i := range 3000 {
		m.metrics[0].series.add(appendKey(nil, []string{[]string{"allow", "deny"}[i%2], fmt.Sprintf("req-%04d", i)}))
	}
	tricky := []string{`a"b`, `back\slash`, "line\nfeed", "\x00nul", "tab\tand\x7fdel", "é ✓ 日本", "-", strings.Repeat("x", 128), `{}=,"`, `\n`, "trailing\\"}
	for i, v := range tricky {
		for j, action := range []string{"allow", "deny"} {
			host := fmt.Sprintf("h%d.example.com", i%3)
			for range i + j + 1 {
				m.metrics[2].series.add(appendKey(nil, []string{action, host, v}))
			}
		}
		m.metrics[1].series.add(appendKey(nil, []string{v}))
	}
	return m
}

// The custom series reach /metrics byte for byte as constant metrics of
// client_golang would write them, in the text format and in the protobuf
// structures of a gather: the same names, help, labels, values and escaping.
func TestExpositionUnchanged(t *testing.T) {
	m := trickyMetrics(t)
	got, want := exposition(t, m, "tessera_x_"), exposition(t, constSeries{m}, "tessera_x_")
	if got != want || !strings.Contains(got, `value="a\"b"`) || !strings.Contains(got, `value="line\nfeed"`) {
		t.Fatalf("exposition:\n%s\nwant:\n%s", got, want)
	}
	gathered := func(c prometheus.Collector) []*dto.MetricFamily {
		reg := prometheus.NewPedanticRegistry()
		reg.MustRegister(c)
		families, err := reg.Gather()
		if err != nil {
			t.Fatal(err)
		}
		return slices.DeleteFunc(families, func(f *dto.MetricFamily) bool { return !strings.HasPrefix(f.GetName(), "tessera_x_") })
	}
	gotFamilies, wantFamilies := gathered(m), gathered(constSeries{m})
	if len(gotFamilies) != 3 || len(gotFamilies) != len(wantFamilies) {
		t.Fatalf("%d families, want %d", len(gotFamilies), len(wantFamilies))
	}
	for i := range gotFamilies {
		if !proto.Equal(gotFamilies[i], wantFamilies[i]) {
			t.Errorf("family %s:\n%v\nwant:\n%v", wantFamilies[i].GetName(), gotFamilies[i], wantFamilies[i])
		}
	}
}

// Concurrent scrapes collect the series one at a time, and each gets the
// whole exposition (run with -race).
func TestConcurrentScrapes(t *testing.T) {
	var inside, most atomic.Int32
	m := trickyMetrics(t)
	m.collecting = func() {
		n := inside.Add(1)
		for {
			if old := most.Load(); n <= old || most.CompareAndSwap(old, n) {
				break
			}
		}
		// Long enough for another scrape to come in, if it could.
		time.Sleep(time.Millisecond)
		inside.Add(-1)
	}
	want := exposition(t, constSeries{m}, "tessera_x_")
	reg := prometheus.NewRegistry()
	reg.MustRegister(m)
	handler := promhttp.HandlerFor(reg, promhttp.HandlerOpts{})
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 10 {
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
				var got strings.Builder
				for line := range strings.Lines(rec.Body.String()) {
					if strings.HasPrefix(strings.TrimPrefix(strings.TrimPrefix(line, "# HELP "), "# TYPE "), "tessera_x_") {
						got.WriteString(line)
					}
				}
				if rec.Code != http.StatusOK || got.String() != want {
					t.Errorf("a concurrent scrape: %d\n%s", rec.Code, got.String())
				}
			}
		})
	}
	wg.Wait()
	if most.Load() != 1 {
		t.Fatalf("%d scrapes collected the series at once", most.Load())
	}
}

// A scrape sends the support metrics while another is sending the series,
// and the series once that one is done.
func TestSupportMetricsDoNotWait(t *testing.T) {
	m := trickyMetrics(t)
	held, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	m.collecting = func() {
		once.Do(func() {
			close(held)
			<-release
		})
	}
	// Room for every metric, so that no scrape waits for its channel.
	first := make(chan prometheus.Metric, 1<<14)
	go m.Collect(first)
	<-held
	second := make(chan prometheus.Metric, 1<<14)
	done := make(chan struct{})
	go func() {
		m.Collect(second)
		close(done)
	}()
	// The dropped decisions, then the series and the overflows of each
	// metric, and the errors of each label: no metric has a when.
	support := 1 + 3*2 + (2+1+3)*len(expr.Causes)
	for i := range support {
		select {
		case metric := <-second:
			if metric.Desc() == m.metrics[0].desc || metric.Desc() == m.metrics[1].desc || metric.Desc() == m.metrics[2].desc {
				t.Fatalf("metric %d of the second scrape is a series", i)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("the second scrape sent %d support metrics of %d", i, support)
		}
	}
	select {
	case metric := <-second:
		t.Fatalf("the second scrape sent %v while the first was sending the series", metric.Desc())
	case <-done:
		t.Fatal("the second scrape ended while the first was sending the series")
	default:
	}
	close(release)
	<-done
}
