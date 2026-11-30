// Package custommetrics counts the decisions of tessera serve in the custom
// metrics of metrics.custom, off the path of the decisions, and exports them,
// with the metrics that describe them, to the private registry of the
// metrics.
//
// # Queue and workers
//
// The goroutine of a decision hands the decision over with Enqueue once it
// is done with it, the decision event included, and answers Envoy without
// waiting: a bounded queue holds the decisions until one of the workers, as
// many as GOMAXPROCS, evaluates the condition and the labels of each metric
// with the engine and counts the decision. The queue holds at most MaxJobs
// decisions and MaxJobBytes of the requests that they retain; a decision that
// does not fit is dropped and counted, and no metric counts it: under
// overload the custom metrics count fewer decisions than tessera made,
// instead of slowing the decisions. From the hand-over on, the activation of
// the decision belongs to the worker that takes it, since it is not safe for
// concurrent use: the evaluation computes the enrichments that the decision
// did not read, and changes the rule being evaluated.
//
// # Series
//
// Each metric keeps its series in a map from the values of its labels,
// joined into one key, to a counter, split into shards with their own locks:
// a decision in an existing series takes a read lock and adds one. A new
// series takes the write lock of its shard and a place among the max_series
// of the metric, reserved on an atomic counter that never passes it, so that
// no interleaving of the workers gives a metric more series; when the metric
// is full, the decision counts as an overflow instead. Series are never
// removed. The map is tessera's own, rather than a vector of client_golang,
// whose series take several times the memory.
//
// # Scrapes
//
// Collect sends the series to one scrape at a time: a concurrent scrape waits
// until the previous one has all of them, so that the work and the
// allocations of collecting the series are those of one scrape at a time.
// What a finished collection allocated stays alive until the registry has
// written its response, which this does not bound. It sends the support
// metrics first,
// without waiting, and the registry collects the metrics of tessera's own
// meanwhile. A series goes to the registry as a metric of tessera's own type,
// whose Write points the registry's structure at blocks allocated once per
// shard and per scrape, and at the pair of each label and value, allocated
// once per scrape and shared by the series that have it, as long as the
// label has few different values, instead of the dozen allocations of a
// constant metric of client_golang.
//
// # Support metrics
//
// tessera_custom_metric_series, tessera_custom_metric_overflow_total,
// tessera_custom_metric_errors_total and tessera_custom_metric_dropped_total
// describe the custom metrics. Each of their series exists from the start,
// at zero: their labels take the names of the metrics and of their
// expressions, and the causes of a failure.
package custommetrics

import (
	"errors"
	"fmt"
	"hash/maphash"
	"runtime"
	"runtime/debug"
	"sync"
	"sync/atomic"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"

	"github.com/gtriggiano/tessera/internal/engine"
	"github.com/gtriggiano/tessera/internal/expr"
	"github.com/gtriggiano/tessera/internal/request"
)

// The bounds of the queue.
const (
	// MaxJobs is the most decisions that wait in the queue.
	MaxJobs = 4096
	// MaxJobBytes bounds the sum of the sizes of the decisions that wait in
	// the queue or that a worker is counting, as jobBytes approximates them.
	MaxJobBytes = 8 << 20
)

// The parts of the size of a job, as jobBytes approximates it. The heap that
// a queued job holds, as BenchmarkJobMemory measures it, is at most that size
// with the headers of a browser, with many small headers and with a long
// path.
const (
	// jobOverhead is what a job holds whatever its request: the request
	// itself, the activation of the decision, with the records of its
	// enrichments, and a map of the headers of a few entries. About 575
	// bytes without a header and without an enrichment, and 300 more for
	// the smallest map of the headers.
	jobOverhead = 1024
	// headerOverhead is what each header holds beyond the bytes of its name
	// and value: its slot in the map of the headers, which Go sizes up to
	// twice the entries, and the rounding of two short strings up to their
	// size classes. From 46 to 94 bytes, depending on the number of headers.
	headerOverhead = 96
)

// jobBytes approximates the memory that a job for the request r retains until
// a worker has counted it: the bytes of r that its client chooses, that is
// its method, host, path and query and the names and values of its headers,
// an eighth more for the rounding of each string up to the size class of
// its allocation, headerOverhead for each header and jobOverhead. It leaves
// out the copies of the sets and of the databases, which a job keeps alive
// while it waits, but which the process holds anyway until a refresh
// replaces them.
func jobBytes(r *request.Request) int64 {
	n := len(r.Method) + len(r.Host) + len(r.Path) + len(r.Query)
	for name, value := range r.Headers {
		n += len(name) + len(value)
	}
	return int64(jobOverhead + n + n/8 + headerOverhead*len(r.Headers))
}

// shards is the number of shards of the series of a metric: a power of two.
const shards = 16

// A key holds the length of each value in one byte.
const _ uint8 = engine.MaxMetricLabelBytes

// Metric is a custom metric as the configuration declares it, besides its
// expressions, which the engine compiles.
type Metric struct {
	// Name is the name of the metric in metrics.custom, which the label
	// metric of the support metrics takes.
	Name string
	// FQName is the name that the metric is exported with.
	FQName string
	// Help is the text of its HELP line.
	Help string
	// MaxSeries is the largest number of its series, at least 1.
	MaxSeries int
}

// Reports receives what the log events report, as *telemetry.Recorder does.
type Reports interface {
	// CustomMetricOverflow counts a decision that the metric did not count
	// because it had its max_series series and the combination of the
	// values of its labels was new.
	CustomMetricOverflow(metric string)
	// CustomMetricsDropped counts a decision that no metric counted because
	// the queue was full.
	CustomMetricsDropped()
}

// Options configures the custom metrics.
type Options struct {
	// Engine makes the decisions and evaluates the metrics, which its
	// Metrics describes.
	Engine *engine.Engine
	// Metrics are the metrics of Engine.Metrics, in the same order.
	Metrics []Metric
	// Reports, when set, receives the overflows and the drops.
	Reports Reports
	// OnPanic, when set, receives a panic recovered in a worker outside the
	// evaluation of an expression; the engine reports the panics of the
	// expressions to its own.
	OnPanic func(*expr.Panic)

	// The bounds and the workers, which tests change: zero values select
	// MaxJobs, MaxJobBytes and GOMAXPROCS workers, and a negative number of
	// workers starts none. counted, when set, is called each time a worker
	// has counted a decision, and collecting each time Collect starts to
	// send the series, with the lock of the scrapes held.
	maxJobs    int
	maxBytes   int64
	workers    int
	counted    func()
	collecting func()
}

// Metrics counts the decisions in the custom metrics, and collects them,
// with the support metrics, for a Prometheus registry. Enqueue and the
// methods of the collector are safe for concurrent use.
type Metrics struct {
	engine    *engine.Engine
	metrics   []metric
	reports   Reports
	onPanic   func(*expr.Panic)
	counted   func()
	maxLabels int

	queue    chan job
	maxBytes int64
	queued   atomic.Int64 // bytes of the jobs queued or being counted
	dropped  atomic.Uint64

	stopping atomic.Bool
	stop     chan struct{}
	once     sync.Once
	workers  sync.WaitGroup

	// scrapes lets one Collect at a time send the series.
	scrapes    sync.Mutex
	collecting func()
}

// job is a decision to count, and its size as jobBytes approximates it.
type job struct {
	d     engine.Decision
	bytes int64
}

// metric is the state of a custom metric.
type metric struct {
	name   string
	desc   *prometheus.Desc
	labels int
	// names are the names of the labels, in the order of the values, which
	// the label pairs of every scrape point at.
	names    []*string
	series   series
	overflow atomic.Uint64
	// expressions are the names of its expressions in a MetricError, when
	// first when it is not the literal true, then labels.<label> for each
	// label in the order of their names; errors counts the failures of the
	// expression i with the cause expr.Causes[j] at i*len(expr.Causes)+j.
	expressions []string
	index       map[string]int
	errors      []atomic.Uint64
}

// causeIndex is the index of each cause in expr.Causes.
var causeIndex = func() map[expr.Cause]int {
	out := make(map[expr.Cause]int, len(expr.Causes))
	for i, c := range expr.Causes {
		out[c] = i
	}
	return out
}()

// failed counts the failure e.
func (mt *metric) failed(e engine.MetricError) {
	i, ok := mt.index[e.Expression]
	j, known := causeIndex[e.Cause]
	if ok && known {
		mt.errors[i*len(expr.Causes)+j].Add(1)
	}
}

// New returns the custom metrics of o.Engine, and starts their workers: Stop
// stops them. It fails when o.Metrics does not describe the metrics of the
// engine, which has at least one.
func New(o Options) (*Metrics, error) {
	if o.Engine == nil {
		return nil, errors.New("custom metrics: no engine")
	}
	info := o.Engine.Metrics()
	if len(info) == 0 || len(info) != len(o.Metrics) {
		return nil, fmt.Errorf("custom metrics: %d metrics described for %d in the engine", len(o.Metrics), len(info))
	}
	if o.maxJobs <= 0 {
		o.maxJobs = MaxJobs
	}
	if o.maxBytes <= 0 {
		o.maxBytes = MaxJobBytes
	}
	if o.workers == 0 {
		o.workers = runtime.GOMAXPROCS(0)
	}
	m := &Metrics{
		engine:     o.Engine,
		metrics:    make([]metric, len(info)),
		reports:    o.Reports,
		onPanic:    o.OnPanic,
		counted:    o.counted,
		collecting: o.collecting,
		queue:      make(chan job, o.maxJobs),
		maxBytes:   o.maxBytes,
		stop:       make(chan struct{}),
	}
	for i, in := range info {
		d := o.Metrics[i]
		if d.Name != in.Name || d.MaxSeries < 1 {
			return nil, fmt.Errorf("custom metrics: metric %d does not describe the metric of the engine", i)
		}
		mt := &m.metrics[i]
		mt.name, mt.labels = d.Name, len(in.Labels)
		mt.desc = prometheus.NewDesc(d.FQName, d.Help, in.Labels, nil)
		for _, l := range in.Labels {
			mt.names = append(mt.names, &l)
		}
		mt.series.init(d.MaxSeries)
		if in.When {
			mt.expressions = append(mt.expressions, engine.MetricWhen)
		}
		for _, l := range in.Labels {
			mt.expressions = append(mt.expressions, engine.MetricLabelsPrefix+l)
		}
		mt.index = make(map[string]int, len(mt.expressions))
		for j, e := range mt.expressions {
			mt.index[e] = j
		}
		mt.errors = make([]atomic.Uint64, len(mt.expressions)*len(expr.Causes))
		m.maxLabels = max(m.maxLabels, mt.labels)
	}
	for range max(o.workers, 0) {
		m.workers.Add(1)
		go m.work()
	}
	return m, nil
}

// Enqueue hands d, the decision of the engine for r, over to the workers,
// and returns at once: it never waits for them. When the queue is full, or
// the size of the job would pass MaxJobBytes, d is dropped and counted, and
// no metric counts it. From the call on, the activation of d belongs to the
// workers: the caller must not evaluate anything else for d, such as its
// decision fields, nor change r. After Stop, Enqueue does nothing.
func (m *Metrics) Enqueue(d engine.Decision, r *request.Request) {
	if m.stopping.Load() {
		return
	}
	// The job keeps only what the workers read: the outcome of the decision
	// and its activation. The rest, such as the upstream headers, whose
	// values can be as large as the request, would stay alive in the queue
	// without jobBytes counting it.
	d.AuditRules, d.IndeterminateRules, d.Errors, d.Response, d.Upstream = nil, nil, nil, nil, nil
	n := jobBytes(r)
	// Reserve the bytes only if they fit, so that a concurrent job over the
	// bound cannot make one that fits fail.
	for {
		queued := m.queued.Load()
		if queued+n > m.maxBytes {
			m.drop()
			return
		}
		if m.queued.CompareAndSwap(queued, queued+n) {
			break
		}
	}
	select {
	case m.queue <- job{d: d, bytes: n}:
	default:
		m.queued.Add(-n)
		m.drop()
	}
}

// drop counts a decision dropped because the queue was full.
func (m *Metrics) drop() {
	m.dropped.Add(1)
	if m.reports != nil {
		m.reports.CustomMetricsDropped()
	}
}

// Stop stops the workers, each once it has counted the decision in its hands,
// and discards the decisions still queued: no metric counts them, and they
// are not counted as dropped. Enqueue does nothing from then on; a call to
// Enqueue in progress can still leave its decision in the queue, where it
// stays until the Metrics is unreachable. Stop can be called again, and does
// nothing on a nil Metrics.
func (m *Metrics) Stop() {
	if m == nil {
		return
	}
	m.once.Do(func() {
		m.stopping.Store(true)
		close(m.stop)
	})
	m.workers.Wait()
	for {
		select {
		case j := <-m.queue:
			m.queued.Add(-j.bytes)
		default:
			return
		}
	}
}

// work counts the decisions of the queue until Stop.
func (m *Metrics) work() {
	defer m.workers.Done()
	values := make([]string, 0, m.maxLabels)
	var key []byte
	for {
		// A stop wins over a job that is ready at the same time.
		select {
		case <-m.stop:
			return
		default:
		}
		select {
		case <-m.stop:
			return
		case j := <-m.queue:
			values, key = m.count(&j.d, values, key)
			// The values hold strings of the request: an idle worker keeps
			// none of them alive.
			clear(values[:cap(values)])
			m.queued.Add(-j.bytes)
			if m.counted != nil {
				m.counted()
			}
		}
	}
}

// count counts d in every metric, with the buffers values and key, which it
// returns, grown. A panic outside the evaluation of an expression, which the
// engine recovers itself, is recovered and reported to OnPanic, and the
// metrics that remain do not count d.
func (m *Metrics) count(d *engine.Decision, values []string, key []byte) (_ []string, _ []byte) {
	defer func() {
		if r := recover(); r != nil && m.onPanic != nil {
			m.onPanic(&expr.Panic{Value: r, Stack: debug.Stack()})
		}
	}()
	for i := range m.metrics {
		mt := &m.metrics[i]
		o := m.engine.EvalMetric(d, i, values)
		for _, e := range o.Errors {
			mt.failed(e)
		}
		// A decision of no engine is not counted either.
		if !o.Counted() {
			continue
		}
		values = o.Values
		key = appendKey(key[:0], values)
		if !mt.series.add(key) {
			mt.overflow.Add(1)
			if m.reports != nil {
				m.reports.CustomMetricOverflow(mt.name)
			}
		}
	}
	return values, key
}

// appendKey appends to key the key of the series of values: each value after
// its length in one byte, so that no two lists of values have the same key.
func appendKey(key []byte, values []string) []byte {
	for _, v := range values {
		key = append(key, byte(len(v)))
		key = append(key, v...)
	}
	return key
}

// splitKey fills values with the values of key, whose series has
// len(values) labels, and returns it. The values are substrings of key.
func splitKey(key string, values []string) []string {
	for i := range values {
		n := int(key[0])
		values[i], key = key[1:1+n], key[1+n:]
	}
	return values
}

// series are the series of a metric: at most max, from the key of their
// values to their counter.
type series struct {
	max   int64
	count atomic.Int64 // the series, at most max
	seed  maphash.Seed
	shard [shards]seriesShard
}

// seriesShard is a shard of the series of a metric.
type seriesShard struct {
	mu       sync.RWMutex
	counters map[string]*atomic.Uint64
	// The padding keeps the locks of two shards off the same cache line.
	_ [64]byte
}

func (s *series) init(limit int) {
	s.max, s.seed = int64(limit), maphash.MakeSeed()
	for i := range s.shard {
		s.shard[i].counters = map[string]*atomic.Uint64{}
	}
}

// add counts one decision in the series of key, which it creates when it is
// new and the metric has fewer than max series, and reports false when the
// series is new and the metric has max series already: the decision is not
// counted.
func (s *series) add(key []byte) bool {
	sh := &s.shard[maphash.Bytes(s.seed, key)&(shards-1)]
	sh.mu.RLock()
	c := sh.counters[string(key)]
	sh.mu.RUnlock()
	if c == nil {
		if s.count.Load() < s.max {
			c = s.create(sh, key)
		} else {
			// The series never decrease: a full metric stays full, and needs
			// no write lock. Another worker can have created this series
			// since the first look, though, and it counts.
			sh.mu.RLock()
			c = sh.counters[string(key)]
			sh.mu.RUnlock()
		}
		if c == nil {
			return false
		}
	}
	c.Add(1)
	return true
}

// create returns the counter of the series of key, in its shard sh, which it
// creates when another goroutine has not, or nil when the series is new and
// the metric has max series.
func (s *series) create(sh *seriesShard, key []byte) *atomic.Uint64 {
	sh.mu.Lock()
	defer sh.mu.Unlock()
	if c := sh.counters[string(key)]; c != nil {
		return c
	}
	if !s.reserve() {
		return nil
	}
	c := new(atomic.Uint64)
	sh.counters[string(key)] = c
	return c
}

// reserve takes a place for a new series, and reports false when the metric
// has max series.
func (s *series) reserve() bool {
	for {
		n := s.count.Load()
		if n >= s.max {
			return false
		}
		if s.count.CompareAndSwap(n, n+1) {
			return true
		}
	}
}

// pairChunk is the number of label pairs allocated at once in a scrape.
const pairChunk = 256

// A label stops sharing its pairs in a scrape once it has given
// internMinValues values and more than half of them were new: its values are
// mostly different, and the map that shares them would cost more than it
// saves.
const internMinValues = 1024

// counted is a series read for a scrape: its key and its count.
type counted struct {
	key   string
	count uint64
}

// seriesSlot is a series of a scrape: the metric that the registry writes,
// and the counter and the value that it points at, allocated together.
type seriesSlot struct {
	metric  seriesMetric
	counter dto.Counter
	value   float64
}

// seriesMetric is a series of a custom metric for one scrape. Its labels
// point at label pairs that other series of the scrape can share; nothing
// changes them once Collect has sent it.
type seriesMetric struct {
	desc    *prometheus.Desc
	labels  []*dto.LabelPair
	counter *dto.Counter
}

func (s *seriesMetric) Desc() *prometheus.Desc { return s.desc }

// Write gives out the labels and the counter of s, as a constant counter of
// client_golang would, without a copy: the registry does not change them.
func (s *seriesMetric) Write(out *dto.Metric) error {
	out.Label, out.Counter = s.labels, s.counter
	return nil
}

// interned is a label pair of a scrape and the value that it points at.
type interned struct {
	pair  dto.LabelPair
	value string
}

// pairs allocates the label pairs of a scrape, pairChunk at a time.
type pairs struct{ chunk []interned }

// pair returns a new pair of the label name and value.
func (p *pairs) pair(name *string, value string) *dto.LabelPair {
	if len(p.chunk) == cap(p.chunk) {
		p.chunk = make([]interned, 0, pairChunk)
	}
	p.chunk = p.chunk[:len(p.chunk)+1]
	in := &p.chunk[len(p.chunk)-1]
	in.value = value
	in.pair.Name, in.pair.Value = name, &in.value
	return &in.pair
}

// labelPairs gives the pairs of the values of one label in a scrape: one
// pair for each value, which the series share, while the label shares them
// (see internMinValues).
type labelPairs struct {
	name *string
	// shared maps each value to its pair; nil once the label does not share
	// them.
	shared           map[string]*dto.LabelPair
	values, distinct int
}

// pair returns the pair of value, allocated from p when it is new.
func (l *labelPairs) pair(value string, p *pairs) *dto.LabelPair {
	if l.shared == nil {
		return p.pair(l.name, value)
	}
	l.values++
	if found := l.shared[value]; found != nil {
		return found
	}
	pair := p.pair(l.name, value)
	if l.distinct++; l.values >= internMinValues && 2*l.distinct > l.values {
		l.shared = nil
	} else {
		l.shared[value] = pair
	}
	return pair
}

// collect sends the series of mt to ch, one shard at a time: it copies the
// keys and the counts of the shard under its read lock, so that a slow
// scrape never holds it while it waits for ch, then builds their metrics in
// two blocks, one of the metrics with their counters and one of the pointers
// to their label pairs.
func (mt *metric) collect(ch chan<- prometheus.Metric) {
	var (
		chunk  pairs
		batch  []counted
		labels = make([]labelPairs, mt.labels)
		values = make([]string, mt.labels)
	)
	for l := range labels {
		labels[l] = labelPairs{name: mt.names[l], shared: map[string]*dto.LabelPair{}}
	}
	for i := range mt.series.shard {
		sh := &mt.series.shard[i]
		sh.mu.RLock()
		for key, c := range sh.counters {
			batch = append(batch, counted{key, c.Load()})
		}
		sh.mu.RUnlock()
		if len(batch) == 0 {
			continue
		}
		slots := make([]seriesSlot, len(batch))
		pointers := make([]*dto.LabelPair, len(batch)*mt.labels)
		for j, b := range batch {
			s := &slots[j]
			s.value = float64(b.count)
			s.counter.Value = &s.value
			s.metric.desc, s.metric.counter = mt.desc, &s.counter
			s.metric.labels = pointers[j*mt.labels : (j+1)*mt.labels : (j+1)*mt.labels]
			// The values are substrings of the key, which the series keeps.
			for l, v := range splitKey(b.key, values) {
				s.metric.labels[l] = labels[l].pair(v, &chunk)
			}
		}
		for j := range slots {
			ch <- &slots[j].metric
		}
		clear(batch)
		batch = batch[:0]
	}
}

// The support metrics.
var (
	seriesDesc = prometheus.NewDesc("tessera_custom_metric_series",
		"The series of each custom metric, by metric.",
		[]string{"metric"}, nil)
	overflowDesc = prometheus.NewDesc("tessera_custom_metric_overflow_total",
		"Decisions that a custom metric did not count because it had max_series series and the combination of the values of its labels was new, by metric.",
		[]string{"metric"}, nil)
	errorsDesc = prometheus.NewDesc("tessera_custom_metric_errors_total",
		"Expressions of the custom metrics that failed, by metric, expression and cause.",
		[]string{"metric", "expression", "cause"}, nil)
	droppedDesc = prometheus.NewDesc("tessera_custom_metric_dropped_total",
		"Decisions that no custom metric counted because their queue was full.",
		nil, nil)
)

// The collector of the custom metrics and of the support metrics.
var _ prometheus.Collector = (*Metrics)(nil)

func (m *Metrics) Describe(ch chan<- *prometheus.Desc) {
	ch <- seriesDesc
	ch <- overflowDesc
	ch <- errorsDesc
	ch <- droppedDesc
	for i := range m.metrics {
		ch <- m.metrics[i].desc
	}
}

// Collect sends the support metrics, then the series, once the scrape that
// is sending them, if any, has all of them.
func (m *Metrics) Collect(ch chan<- prometheus.Metric) {
	ch <- prometheus.MustNewConstMetric(droppedDesc, prometheus.CounterValue, float64(m.dropped.Load()))
	for i := range m.metrics {
		mt := &m.metrics[i]
		ch <- prometheus.MustNewConstMetric(seriesDesc, prometheus.GaugeValue, float64(mt.series.count.Load()), mt.name)
		ch <- prometheus.MustNewConstMetric(overflowDesc, prometheus.CounterValue, float64(mt.overflow.Load()), mt.name)
		for j, e := range mt.expressions {
			for k, c := range expr.Causes {
				ch <- prometheus.MustNewConstMetric(errorsDesc, prometheus.CounterValue, float64(mt.errors[j*len(expr.Causes)+k].Load()), mt.name, e, string(c))
			}
		}
	}
	m.scrapes.Lock()
	defer m.scrapes.Unlock()
	if m.collecting != nil {
		m.collecting()
	}
	for i := range m.metrics {
		m.metrics[i].collect(ch)
	}
}
