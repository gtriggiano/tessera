package engine

import (
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/gtriggiano/tessera/internal/enrichment"
	"github.com/gtriggiano/tessera/internal/expr"
	"github.com/gtriggiano/tessera/internal/mmdbtest"
	"github.com/gtriggiano/tessera/internal/sets"
)

// metricPolicy denies the requests of 198.51.100.0/24 and allows those of
// 192.0.2.0/24, and declares three custom metrics: one of every decision,
// one of the denials and one of the hosts of the set partners.
func metricPolicy(audit bool) Policy {
	return Policy{Audit: audit, DefaultAction: Deny, Rules: []Rule{
		{Name: "hosting", When: `has(client.ip) && client.ip.inCidr("198.51.100.0/24")`, Action: Deny},
		{Name: "office", When: `has(client.ip) && client.ip.inCidr("192.0.2.0/24")`, Action: Allow},
	}, Metrics: []Metric{
		{Name: "partners", When: `sets.partners.contains(request.host)`, Labels: []NamedExpression{{"asn", `string(asn.number)`}}},
		{Name: "denials", When: `decision.action == "deny"`, Labels: []NamedExpression{
			{"rule", `decision.rule`}, {"reason", `decision.reason`}, {"enforced", `string(decision.enforced)`},
		}},
		{Name: "by_country", When: "true", Labels: []NamedExpression{
			{"host", `request.host`}, {"country", `geo.country.code`}, {"tag", `request.headers["x-tag"]`}, {"action", `decision.action`},
		}},
	}}
}

func TestMetrics(t *testing.T) {
	dbs := databaseStore(t, mmdbtest.CityDatabase(6), mmdbtest.ASNDatabase())
	e := newEngine(t, metricPolicy(false), Options{Sets: setStore(t, sets.Fail, false), Databases: dbs})
	wantInfo := []MetricInfo{
		{Name: "by_country", Labels: []string{"action", "country", "host", "tag"}},
		{Name: "denials", Labels: []string{"enforced", "reason", "rule"}, When: true},
		{Name: "partners", Labels: []string{"asn"}, When: true},
	}
	if got := e.Metrics(); !reflect.DeepEqual(got, wantInfo) {
		t.Fatalf("metrics %+v\nwant %+v", got, wantInfo)
	}
	for _, tc := range []struct {
		name    string
		client  string
		headers map[string]string
		want    []MetricOutcome
	}{
		{"allowed", "192.0.2.7", map[string]string{"x-tag": "a"}, []MetricOutcome{
			{When: ResultTrue, Values: []string{"allow", "IT", "api.example.com", "a"}},
			{When: ResultFalse},
			{When: ResultTrue, Values: []string{"64496"}},
		}},
		{"denied, a label fails", "198.51.100.7", nil, []MetricOutcome{
			{When: ResultTrue, Values: []string{"deny", "US", "api.example.com", "-"}, Errors: []MetricError{{"labels.tag", expr.CauseExpression}}},
			{When: ResultTrue, Values: []string{"true", "rule", "hosting"}},
			{When: ResultTrue, Values: []string{"64500"}},
		}},
		{"default, empty values and a value that is not UTF-8", "203.0.113.7", map[string]string{"x-tag": "a\xffb"}, []MetricOutcome{
			{When: ResultTrue, Values: []string{"deny", "JP", "api.example.com", "-"}, Errors: []MetricError{{"labels.tag", expr.CauseExpression}}},
			{When: ResultTrue, Values: []string{"true", "default", "default"}},
			{When: ResultTrue, Values: []string{"0"}},
		}},
		{"no client address", "", map[string]string{"x-tag": ""}, []MetricOutcome{
			{When: ResultTrue, Values: []string{"deny", "-", "api.example.com", "-"}, Errors: []MetricError{{"labels.country", expr.CauseClientIPMissing}}},
			{When: ResultTrue, Values: []string{"true", "default", "default"}},
			{When: ResultTrue, Values: []string{"-"}, Errors: []MetricError{{"labels.asn", expr.CauseClientIPMissing}}},
		}},
	} {
		r := req(tc.client)
		r.Headers = tc.headers
		d := e.Decide(r)
		if got := e.EvalMetrics(&d); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: %+v\nwant %+v", tc.name, got, tc.want)
		}
	}
}

// The attributes of decision give the outcome of the decision: a denial that
// the policy in audit mode lets through, and a deny rule whose condition
// cannot be evaluated.
func TestMetricsReadTheDecision(t *testing.T) {
	audit := newEngine(t, metricPolicy(true), Options{Sets: setStore(t, sets.Fail, false), Databases: databaseStore(t, mmdbtest.CityDatabase(6), mmdbtest.ASNDatabase())})
	d := audit.Decide(req("198.51.100.7"))
	if got := audit.EvalMetric(&d, 1, nil); !reflect.DeepEqual(got, MetricOutcome{When: ResultTrue, Values: []string{"false", "rule", "hosting"}}) {
		t.Errorf("audit: %+v", got)
	}
	e := newEngine(t, Policy{DefaultAction: Allow, Rules: []Rule{{Name: "tagged", When: `request.headers["x-missing"] == "x"`, Action: Deny}},
		Metrics: []Metric{{Name: "decisions", When: "true", Labels: []NamedExpression{{"action", `decision.action`}, {"reason", `decision.reason`}, {"rule", `decision.rule`}}}},
	}, Options{})
	d = e.Decide(req("192.0.2.7"))
	if got := e.EvalMetric(&d, 0, nil); !reflect.DeepEqual(got, MetricOutcome{When: ResultTrue, Values: []string{"deny", "error", "tagged"}}) {
		t.Errorf("reason error: %+v", got)
	}
}

// A condition that cannot be evaluated leaves the decision out, with its
// cause.
func TestMetricConditionFails(t *testing.T) {
	e := newEngine(t, metricPolicy(false), Options{Sets: setStore(t, sets.Fail, true), Databases: databaseStore(t, mmdbtest.CityDatabase(6), mmdbtest.ASNDatabase())})
	d := e.Decide(req("192.0.2.7"))
	want := MetricOutcome{When: ResultIndeterminate, Cause: expr.CauseSetUnavailable, Errors: []MetricError{{"when", expr.CauseSetUnavailable}}}
	if got := e.EvalMetric(&d, 2, nil); !reflect.DeepEqual(got, want) || got.Counted() {
		t.Errorf("%+v\nwant %+v", got, want)
	}
	if got := e.EvalMetric(&d, 1, nil); got.Counted() || got.When != ResultFalse {
		t.Errorf("when false: %+v", got)
	}
}

// A value longer than MaxMetricLabelBytes is cut at a character boundary.
func TestMetricLabelLength(t *testing.T) {
	e := newEngine(t, Policy{DefaultAction: Allow, Metrics: []Metric{{Name: "tags", When: "true", Labels: []NamedExpression{{"tag", `request.headers["x-tag"]`}}}}}, Options{})
	exact := strings.Repeat("a", MaxMetricLabelBytes)
	for value, want := range map[string]string{
		exact:                           exact,
		exact + "b":                     exact,
		strings.Repeat("a", 127) + "é":  strings.Repeat("a", 127),
		strings.Repeat("a", 126) + "éb": strings.Repeat("a", 126) + "é",
		strings.Repeat("a", 126) + "🙂":  strings.Repeat("a", 126),
		"-":                             "-",
		strings.Repeat("é", 70):         strings.Repeat("é", 64),
	} {
		r := req("192.0.2.7")
		r.Headers["x-tag"] = value
		d := e.Decide(r)
		got := e.EvalMetric(&d, 0, nil)
		if len(got.Values) != 1 || got.Values[0] != want || got.Errors != nil {
			t.Errorf("%q: %+v, want %q", value, got, want)
		}
	}
}

// A panic in a condition or in a label is recovered, reported without a rule,
// and fails that expression only.
func TestMetricPanics(t *testing.T) {
	var mu sync.Mutex
	var reported []*expr.Panic
	e := newEngine(t, Policy{DefaultAction: Allow, Metrics: []Metric{
		{Name: "a", When: `request.host != ""`, Labels: []NamedExpression{{"host", `request.host`}}},
		{Name: "b", When: "true", Labels: []NamedExpression{{"broken", `request.host`}, {"host", `request.host`}}},
	}}, Options{OnPanic: func(p *expr.Panic) {
		mu.Lock()
		defer mu.Unlock()
		reported = append(reported, p)
	}})
	e.metrics[0].when = panicking{}
	e.metrics[1].labels[0].value = panickingString{}
	d := e.Decide(req("192.0.2.7"))
	want := []MetricOutcome{
		{When: ResultIndeterminate, Cause: expr.CausePanic, Errors: []MetricError{{"when", expr.CausePanic}}},
		{When: ResultTrue, Values: []string{"-", "api.example.com"}, Errors: []MetricError{{"labels.broken", expr.CausePanic}}},
	}
	if got := e.EvalMetrics(&d); !reflect.DeepEqual(got, want) {
		t.Errorf("%+v\nwant %+v", got, want)
	}
	if len(reported) != 2 || reported[0].Rule != "" || reported[1].Rule != "" || reported[0].Value != "corrupt state" || !strings.Contains(string(reported[0].Stack), "metrics_test.go") {
		t.Errorf("reported %v, want two panics without a rule", reported)
	}
	if d.Action != Allow || d.Rule != DefaultRule {
		t.Errorf("the decision changed: %+v", d)
	}
}

// The metrics read what the decision read: its activation, with the records
// of the enrichments, and the snapshots of the sets and the databases taken
// when it started.
func TestMetricsShareTheDecision(t *testing.T) {
	dbs := databaseStore(t, mmdbtest.CityDatabase(6), mmdbtest.ASNDatabase())
	partners := setStore(t, sets.Fail, false)
	e := newEngine(t, Policy{DefaultAction: Deny, Rules: []Rule{{Name: "all", When: `request.host != ""`, Action: Allow}},
		DecisionFields: []NamedExpression{{"a", `request.host`}},
		Metrics: []Metric{{Name: "m", When: `sets.partners.contains(request.host)`, Labels: []NamedExpression{
			{"asn", `string(asn.number)`}, {"country", `geo.country.code`}, {"recorded", `request.host`},
		}}},
	}, Options{Sets: partners, Databases: dbs})
	var inputs []*expr.Input
	e.rules[0].when = recordingCondition{&inputs}
	e.fields[0].value = recordingString{&inputs}
	e.metrics[0].labels[2].value = recordingString{&inputs}
	d := e.Decide(req("192.0.2.7"))
	_ = e.DecisionFields(d)
	// The set and the databases change after the decision.
	replaceDatabase(t, dbs, enrichment.Geo, mmdbtest.BrokenDatabase("geo"))
	replaceDatabase(t, dbs, enrichment.ASN, mmdbtest.BrokenDatabase("asn"))
	empty, _ := sets.FromValues(sets.String, nil, 10)
	if err := partners.Replace("partners", empty); err != nil {
		t.Fatal(err)
	}
	want := MetricOutcome{When: ResultTrue, Values: []string{"64496", "IT", "x"}}
	if got := e.EvalMetric(&d, 0, nil); !reflect.DeepEqual(got, want) {
		t.Errorf("%+v\nwant %+v", got, want)
	}
	if len(inputs) != 3 || inputs[0] != inputs[1] || inputs[1] != inputs[2] {
		t.Errorf("the rule, the field and the label had %d activations, want the same one", len(inputs))
	}
	// A later decision reads the new copies.
	d = e.Decide(req("192.0.2.7"))
	if got := e.EvalMetric(&d, 0, nil); got.When != ResultFalse {
		t.Errorf("later decision: %+v", got)
	}
}

// EvalMetric appends the values to the array it is given, when it has room.
func TestMetricValuesReuse(t *testing.T) {
	e := newEngine(t, Policy{DefaultAction: Allow, Metrics: []Metric{{Name: "m", When: "true", Labels: []NamedExpression{{"a", `request.host`}, {"b", `request.path`}}}}}, Options{})
	d := e.Decide(req("192.0.2.7"))
	buf := make([]string, 1, 2)
	got := e.EvalMetric(&d, 0, buf)
	if !reflect.DeepEqual(got.Values, []string{"api.example.com", "/v1/orders"}) || &got.Values[0] != &buf[:1][0] {
		t.Errorf("values %v, not in the array given", got.Values)
	}
}

// A policy without metrics, and a decision of no Engine, evaluate nothing.
func TestNoMetrics(t *testing.T) {
	plain := newEngine(t, Policy{DefaultAction: Allow}, Options{})
	d := plain.Decide(req("192.0.2.7"))
	if plain.Metrics() != nil || plain.EvalMetrics(&d) != nil {
		t.Errorf("policy without metrics: %v, %v", plain.Metrics(), plain.EvalMetrics(&d))
	}
	e := newEngine(t, metricPolicy(false), Options{Sets: setStore(t, sets.Fail, false), Databases: databaseStore(t, mmdbtest.CityDatabase(6), mmdbtest.ASNDatabase())})
	foreign := Decision{Action: Allow, Enforced: true}
	if got := e.EvalMetrics(&foreign); got != nil {
		t.Errorf("decision of no engine: %v", got)
	}
	if got := e.EvalMetric(&foreign, 0, nil); !reflect.DeepEqual(got, MetricOutcome{}) || got.Counted() {
		t.Errorf("decision of no engine: %+v", got)
	}
}

func TestNewRejectsAnInvalidMetric(t *testing.T) {
	label := []NamedExpression{{"rule", `decision.rule`}}
	for name, p := range map[string]Policy{
		"when not a bool":          {DefaultAction: Allow, Metrics: []Metric{{Name: "m", When: `decision.rule`, Labels: label}}},
		"label reads the query":    {DefaultAction: Allow, Metrics: []Metric{{Name: "m", When: "true", Labels: []NamedExpression{{"q", `request.query`}}}}},
		"label not a string":       {DefaultAction: Allow, Metrics: []Metric{{Name: "m", When: "true", Labels: []NamedExpression{{"e", `decision.enforced`}}}}},
		"repeated metric":          {DefaultAction: Allow, Metrics: []Metric{{Name: "m", When: "true", Labels: label}, {Name: "m", When: "true", Labels: label}}},
		"repeated label":           {DefaultAction: Allow, Metrics: []Metric{{Name: "m", When: "true", Labels: append(label, label...)}}},
		"decision in a rule":       {DefaultAction: Allow, Rules: []Rule{{Name: "r", When: `decision.action == "deny"`, Action: Deny}}},
		"decision in a header":     {DefaultAction: Allow, UpstreamHeaders: []NamedExpression{{"x-rule", `decision.rule`}}},
		"decision in a field":      {DefaultAction: Allow, DecisionFields: []NamedExpression{{"rule_name", `decision.rule`}}},
		"geo without its database": {DefaultAction: Allow, Metrics: []Metric{{Name: "m", When: "true", Labels: []NamedExpression{{"c", `geo.country.code`}}}}},
	} {
		if _, err := New(p, Options{}); err == nil {
			t.Errorf("%s: New accepted the policy", name)
		}
	}
}

// Each decision is decided on its goroutine, then handed over to another
// one, which evaluates the metrics with its activation (run with -race).
func TestMetricsOnAnotherGoroutine(t *testing.T) {
	e := newEngine(t, metricPolicy(false), Options{Sets: setStore(t, sets.Fail, false), Databases: databaseStore(t, mmdbtest.CityDatabase(6), mmdbtest.ASNDatabase())})
	decisions := make(chan Decision, 64)
	var deciders, workers sync.WaitGroup
	for w := range 4 {
		deciders.Go(func() {
			for i := range 200 {
				client := fmt.Sprintf("192.0.2.%d", (w*200+i)%250+1)
				d := e.Decide(req(client))
				_ = e.DecisionFields(d)
				decisions <- d
			}
		})
	}
	for range 4 {
		workers.Go(func() {
			var values []string
			for d := range decisions {
				for i := range e.Metrics() {
					o := e.EvalMetric(&d, i, values)
					if i == 0 && (!o.Counted() || o.Values[1] != "IT" || o.Values[0] != "allow") {
						t.Errorf("by_country: %+v", o)
					}
					values = o.Values
				}
			}
		})
	}
	deciders.Wait()
	close(decisions)
	workers.Wait()
}
