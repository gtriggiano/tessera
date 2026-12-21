package e2e

// The helpers of the report of the load measurement that need no Docker:
// they build without a tag, so that make check runs their tests.

import (
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/gtriggiano/tessera/internal/metrics"
)

// lastBucket is the last finite bound of the buckets of
// tessera_decision_duration_seconds, in µs. The results hold a decision
// quantile past it as +Inf, which the report prints as over this bound.
var lastBucket = 1e6 * metrics.DurationBuckets[len(metrics.DurationBuckets)-1]

// histogramBuckets returns the upper bounds of the buckets of the histogram
// name, sorted, +Inf last, and the observations from before to after at or
// below each bound, all its labels together.
func histogramBuckets(before, after map[string]float64, name string) ([]float64, map[float64]float64) {
	counts := map[float64]float64{}
	for series, v := range after {
		metric, labels, _ := strings.Cut(series, "{")
		if metric != name+"_bucket" {
			continue
		}
		_, le, _ := strings.Cut(labels, `le="`)
		le, _, _ = strings.Cut(le, `"`)
		bound, err := strconv.ParseFloat(le, 64)
		if err != nil {
			continue
		}
		counts[bound] += v - before[series]
	}
	return slices.Sorted(maps.Keys(counts)), counts
}

// histogramQuantile returns the q-quantile of the observations of the
// histogram name from before to after, all its labels together, by linear
// interpolation in the bucket that holds it, as histogram_quantile does in
// PromQL. It returns NaN when the histogram has no observations, and +Inf
// when the quantile is past the last finite bound, where the histogram
// cannot place it: PromQL returns that bound instead.
func histogramQuantile(before, after map[string]float64, name string, q float64) float64 {
	bounds, counts := histogramBuckets(before, after, name)
	total := counts[math.Inf(1)]
	if total == 0 {
		return math.NaN()
	}
	rank := q * total
	lower, below := 0.0, 0.0
	for _, b := range bounds {
		if counts[b] >= rank {
			if math.IsInf(b, 1) {
				return b
			}
			return lower + (b-lower)*(rank-below)/(counts[b]-below)
		}
		lower, below = b, counts[b]
	}
	return math.NaN()
}

// histogramOver returns the last finite bound of the histogram name, and the
// share of the observations from before to after above it, which
// histogramQuantile cannot place: NaN when the histogram has no observations.
func histogramOver(before, after map[string]float64, name string) (bound, share float64) {
	bounds, counts := histogramBuckets(before, after, name)
	if len(bounds) < 2 {
		return math.NaN(), math.NaN()
	}
	bound = bounds[len(bounds)-2]
	total := counts[math.Inf(1)]
	return bound, (total - counts[bound]) / total
}

func median(sorted []float64) float64 {
	n := len(sorted)
	if n%2 == 1 {
		return sorted[n/2]
	}
	return (sorted[n/2-1] + sorted[n/2]) / 2
}

// summarizeRuns returns the median and the range of the sorted values of a
// measure over its runs, as the report prints them: "median [min, max]".
// +Inf, a decision quantile past the last bucket, sorts last and prints as
// over lastBucket; a median that it enters prints as over the median with
// lastBucket in its place.
func summarizeRuns(sorted []float64) string {
	bounded := make([]float64, len(sorted))
	for i, v := range sorted {
		bounded[i] = v
		if math.IsInf(v, 1) {
			bounded[i] = lastBucket
		}
	}
	format := func(v, bound float64) string {
		if math.IsInf(v, 1) {
			return fmt.Sprintf("over %.1f", bound)
		}
		return fmt.Sprintf("%.1f", v)
	}
	last := len(sorted) - 1
	return fmt.Sprintf("%14s [%s, %s]", format(median(sorted), median(bounded)), format(sorted[0], bounded[0]), format(sorted[last], bounded[last]))
}

// overMeasure returns the name of the measure of phase that holds the share
// of the decisions over bound, the last finite bound of
// tessera_decision_duration_seconds, in seconds.
func overMeasure(phase string, bound float64) string {
	return fmt.Sprintf("%s/tessera: decisions over %g ms %%", phase, 1e3*bound)
}

// marshalResults returns the results in JSON, for LOAD_OUTPUT. JSON has no
// infinity: a decision quantile past the last bucket is the string +Inf.
func marshalResults(results map[string][]map[string]float64) ([]byte, error) {
	written := map[string][]map[string]any{}
	for configuration, runs := range results {
		for _, run := range runs {
			values := map[string]any{}
			for name, v := range run {
				values[name] = v
				if math.IsInf(v, 1) {
					values[name] = "+Inf"
				}
			}
			written[configuration] = append(written[configuration], values)
		}
	}
	return json.MarshalIndent(written, "", "  ")
}

// decisionScrape returns the samples of a scrape of
// tessera_decision_duration_seconds with the cumulative counts of the
// buckets 0.001, 0.01, 0.1 and +Inf of the actions allow and deny, and
// samples of other metrics, which the helpers must ignore.
func decisionScrape(allow, deny [4]float64) map[string]float64 {
	m := map[string]float64{
		`tessera_decision_duration_seconds_sum{action="allow"}`:           1,
		`tessera_decision_duration_seconds_count{action="allow"}`:         allow[3],
		`tessera_set_refresh_duration_seconds_bucket{le="0.001",set="a"}`: 1000,
		`tessera_set_refresh_duration_seconds_bucket{le="+Inf",set="a"}`:  1000,
	}
	for i, le := range []string{"0.001", "0.01", "0.1", "+Inf"} {
		m[`tessera_decision_duration_seconds_bucket{action="allow",le="`+le+`"}`] = allow[i]
		m[`tessera_decision_duration_seconds_bucket{action="deny",le="`+le+`"}`] = deny[i]
	}
	return m
}

func TestHistogramQuantile(t *testing.T) {
	const name = "tessera_decision_duration_seconds"
	// Together, 50 observations up to 1 ms, 100 up to 10 ms, 140 up to
	// 100 ms and 200 in all: 60 are past the last finite bound.
	window := decisionScrape([4]float64{40, 80, 95, 100}, [4]float64{10, 20, 45, 100})
	// The same window after 1,000 earlier observations of each action, up
	// to 1 ms, which the quantiles must not count.
	earlier := decisionScrape([4]float64{1000, 1000, 1000, 1000}, [4]float64{1000, 1000, 1000, 1000})
	later := map[string]float64{}
	for series, v := range window {
		later[series] = v + earlier[series]
	}
	for _, c := range []struct {
		name          string
		before, after map[string]float64
	}{{"from nothing", nil, window}, {"from earlier observations", earlier, later}} {
		for _, q := range []struct {
			q, want float64
		}{
			{0.25, 0.001}, // on the bound 1 ms
			{0.5, 0.01},   // on the bound 10 ms
			{0.6, 0.055},  // in the bucket from 10 to 100 ms: 20 of its 40
			{0.7, 0.1},    // on the last finite bound
			{0.71, math.Inf(1)},
			{0.99, math.Inf(1)},
		} {
			got := histogramQuantile(c.before, c.after, name, q.q)
			if math.IsInf(q.want, 1) && !math.IsInf(got, 1) || !math.IsInf(q.want, 1) && math.Abs(got-q.want) > 1e-12 {
				t.Errorf("%s: quantile %v: %v, want %v", c.name, q.q, got, q.want)
			}
		}
		bound, share := histogramOver(c.before, c.after, name)
		if bound != 0.1 || math.Abs(share-0.3) > 1e-12 {
			t.Errorf("%s: over: bound %v, share %v, want 0.1 and 0.3", c.name, bound, share)
		}
		if got, want := overMeasure("rate=08000", bound), "rate=08000/tessera: decisions over 100 ms %"; got != want {
			t.Errorf("%s: measure of the share over the last bound: %q, want %q", c.name, got, want)
		}
	}

	// The action allow alone gives another quantile: with both actions, the
	// helpers sum them.
	alone := decisionScrape([4]float64{40, 80, 95, 100}, [4]float64{})
	if got := histogramQuantile(nil, alone, name, 0.6); math.Abs(got-0.0055) > 1e-12 {
		t.Errorf("allow alone: quantile 0.6: %v, want 0.0055", got)
	}

	for _, c := range []struct {
		name          string
		before, after map[string]float64
	}{{"no observation in the window", earlier, earlier}, {"no histogram", nil, map[string]float64{"process_cpu_seconds_total": 1}}} {
		if got := histogramQuantile(c.before, c.after, name, 0.5); !math.IsNaN(got) {
			t.Errorf("%s: quantile 0.5: %v, want NaN", c.name, got)
		}
		if _, share := histogramOver(c.before, c.after, name); !math.IsNaN(share) {
			t.Errorf("%s: share over the last bound: %v, want NaN", c.name, share)
		}
	}
}

func TestSummarizeRuns(t *testing.T) {
	inf := math.Inf(1)
	if lastBucket != 100000 {
		t.Fatalf("lastBucket: %v µs, want 100000, the last bound of DurationBuckets", lastBucket)
	}
	for _, c := range []struct {
		sorted []float64
		want   string
	}{
		{[]float64{1, 2, 3}, "           2.0 [1.0, 3.0]"},
		{[]float64{1, 2}, "           1.5 [1.0, 2.0]"},
		{[]float64{12345.6}, "       12345.6 [12345.6, 12345.6]"},
		{[]float64{80000, 90000, inf}, "       90000.0 [80000.0, over 100000.0]"},
		{[]float64{80000, inf, inf}, " over 100000.0 [80000.0, over 100000.0]"},
		// The median of 80000 and a value over 100000 is over 90000.
		{[]float64{80000, inf}, "  over 90000.0 [80000.0, over 100000.0]"},
		{[]float64{inf}, " over 100000.0 [over 100000.0, over 100000.0]"},
		// Other measures can be larger than the bound, such as the calls of a
		// window: only +Inf is over it.
		{[]float64{120000, 240000, 360000}, "      240000.0 [120000.0, 360000.0]"},
	} {
		if got := summarizeRuns(c.sorted); got != c.want {
			t.Errorf("summarizeRuns(%v): %q, want %q", c.sorted, got, c.want)
		}
	}
}

func TestMarshalResults(t *testing.T) {
	out, err := marshalResults(map[string][]map[string]float64{
		"GOMEMLIMIT unset": {
			{"rate=08000/tessera: decision p99 µs": 178.9, "rate=08000/tessera: decision p99.9 µs": math.Inf(1)},
			{"rate=08000/tessera: decision p99 µs": 177.9},
		},
	})
	if err != nil {
		t.Fatalf("marshalResults: %v", err)
	}
	want := `{
  "GOMEMLIMIT unset": [
    {
      "rate=08000/tessera: decision p99 µs": 178.9,
      "rate=08000/tessera: decision p99.9 µs": "+Inf"
    },
    {
      "rate=08000/tessera: decision p99 µs": 177.9
    }
  ]
}`
	if string(out) != want {
		t.Errorf("marshalResults:\n%s\nwant\n%s", out, want)
	}
}
