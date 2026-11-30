package config

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestCustomMetrics(t *testing.T) {
	c := mustParse(t, `
enrichment:
  geo:
    database: geo.mmdb
sets:
  served_hosts:
    type: string
    values: [www.example.com]
metrics:
  custom:
    geo_decisions:
      description: Decisions by host and country.
      labels:
        host: 'sets.served_hosts.contains(request.host) ? request.host : "other"'
        country: geo.country.code
      max_series: 5000
    denials:
      when: decision.action == "deny"
      labels:
        rule: decision.rule
      max_series: 100
policy:
  default_action: deny
`, nil)
	want := map[string]CustomMetric{
		"geo_decisions": {Description: "Decisions by host and country.", When: AlwaysTrue, Labels: map[string]Expression{"host": `sets.served_hosts.contains(request.host) ? request.host : "other"`, "country": "geo.country.code"}, MaxSeries: 5000},
		"denials":       {When: `decision.action == "deny"`, Labels: map[string]Expression{"rule": "decision.rule"}, MaxSeries: 100},
	}
	if !reflect.DeepEqual(c.Metrics.Custom, want) {
		t.Fatalf("got %+v\nwant %+v", c.Metrics.Custom, want)
	}
	if got := c.CustomMetricNames(); !slices.Equal(got, []string{"denials", "geo_decisions"}) {
		t.Errorf("names %v", got)
	}
	// The set and the database are read by a metric only: no warning.
	if w := c.Warnings(); len(w) != 0 {
		t.Errorf("warnings %v", w)
	}
	if got := c.Metrics.Custom["geo_decisions"].Help("geo_decisions"); got != "Decisions by host and country." {
		t.Errorf("help %q", got)
	}
	if got := c.Metrics.Custom["denials"].Help("denials"); got != "Decisions counted by metrics.custom.denials." {
		t.Errorf("default help %q", got)
	}
	if got := CustomMetricName("denials"); got != "tessera_x_denials_total" {
		t.Errorf("exported name %q", got)
	}
	// Without metrics.custom, there is no metric.
	if c := mustParse(t, "policy: {default_action: deny}\n", nil); c.Metrics.Custom == nil || len(c.Metrics.Custom) != 0 || len(c.CustomMetricNames()) != 0 {
		t.Errorf("default %v", c.Metrics.Custom)
	}
}

// The largest configuration of metrics.custom: 8 metrics of 10 labels, whose
// max_series add up to the limit; a name of the longest length, and a name
// that is a reserved word of the expression language, which a set cannot
// take.
func TestCustomMetricLimits(t *testing.T) {
	var b strings.Builder
	b.WriteString("policy: {default_action: deny}\nmetrics:\n  custom:\n")
	names := []string{"in", strings.Repeat("m", MaxCustomMetricNameLength)}
	for i := 2; i < MaxCustomMetrics; i++ {
		names = append(names, fmt.Sprintf("m%d", i))
	}
	for i, name := range names {
		series := MaxSeriesPerMetric
		if i > 0 {
			series = (MaxCustomMetricSeries - MaxSeriesPerMetric) / (MaxCustomMetrics - 1)
		}
		if i == MaxCustomMetrics-1 {
			series = MaxCustomMetricSeries - MaxSeriesPerMetric - series*(MaxCustomMetrics-2)
		}
		fmt.Fprintf(&b, "    %s:\n      labels:\n", name)
		for j := range MaxCustomMetricLabels {
			label := fmt.Sprintf("l%d", j)
			if j == 0 {
				label = strings.Repeat("l", MaxLabelNameLength)
			}
			fmt.Fprintf(&b, "        %s: decision.rule\n", label)
		}
		fmt.Fprintf(&b, "      max_series: %d\n", series)
	}
	c := mustParse(t, b.String(), nil)
	total := 0
	for _, m := range c.Metrics.Custom {
		total += m.MaxSeries
		if len(m.Labels) != MaxCustomMetricLabels {
			t.Errorf("%d labels", len(m.Labels))
		}
	}
	if len(c.Metrics.Custom) != MaxCustomMetrics || total != MaxCustomMetricSeries {
		t.Errorf("%d metrics, %d series", len(c.Metrics.Custom), total)
	}
	if _, err := parse(t, strings.Replace(b.String(), "max_series: 100000", "max_series: 99999", 1)+"    one_more:\n      labels: {a: decision.rule}\n      max_series: 1\n", nil); err == nil || !strings.Contains(err.Error(), "more than 8 metrics") {
		t.Errorf("a ninth metric: %v", err)
	}
}

func TestInvalidCustomMetrics(t *testing.T) {
	const deny = "policy:\n  default_action: deny\n"
	metric := func(lines string) string {
		return deny + "metrics:\n  custom:\n    denials:\n" + lines
	}
	const label = "      labels:\n        rule: decision.rule\n"
	const series = "      max_series: 10\n"
	for _, tc := range []struct{ name, yaml, want string }{
		{"metrics not a mapping", deny + "metrics: []\n", "metrics (line 3, column 10): expected a mapping"},
		{"unknown metrics key", deny + "metrics:\n  builtin: {}\n", "metrics.builtin (line 4, column 3): unknown key"},
		{"custom not a mapping", deny + "metrics:\n  custom: []\n", "metrics.custom (line 4, column 11): expected a mapping"},
		{"name", deny + "metrics:\n  custom:\n    Denials" + secret + ": {labels: {rule: decision.rule}, max_series: 1}\n", "metrics.custom (line 5, column 5): expected a name of lowercase letters, digits and underscores that starts with a letter, at most 63 characters"},
		{"name with a hyphen", deny + "metrics:\n  custom:\n    geo-decisions: {labels: {rule: decision.rule}, max_series: 1}\n", "metrics.custom (line 5, column 5): expected a name of lowercase letters, digits and underscores that starts with a letter, at most 63 characters"},
		{"long name", deny + "metrics:\n  custom:\n    " + strings.Repeat("m", MaxCustomMetricNameLength+1) + ": {labels: {rule: decision.rule}, max_series: 1}\n", "metrics.custom (line 5, column 5): expected a name of lowercase letters, digits and underscores that starts with a letter, at most 63 characters"},
		{"repeated name", metric(label+series) + "    denials: {labels: {rule: decision.rule}, max_series: 1}\n", "metrics.custom.denials (line 9, column 5): duplicate key"},
		{"metric not a mapping", deny + "metrics:\n  custom:\n    denials: []\n", "metrics.custom.denials (line 5, column 14): expected a mapping"},
		{"unknown metric key", metric(label + series + "      help: x\n"), "metrics.custom.denials.help (line 9, column 7): unknown key"},
		{"description", metric("      description: " + strings.Repeat("a", MaxDescriptionBytes+1) + "\n" + label + series), "metrics.custom.denials.description (line 6, column 20): longer than 1024 bytes"},
		{"empty when", metric("      when: \"\"\n" + label + series), "metrics.custom.denials.when (line 6, column 14): the expression is empty"},
		{"when not a bool", metric("      when: decision.rule\n" + label + series), "metrics.custom.denials.when (line 6, column 13): the condition must be a bool, not string"},
		{"when error", metric("      when: decision.actin == \"deny\"\n" + label + series), "metrics.custom.denials.when (line 6, column 21): undefined field 'actin'"},
		{"when reads the query", metric("      when: request.query == \"" + secret + "\"\n" + label + series), "metrics.custom.denials.when (line 6, column 13): a custom metric cannot read request.query"},
		{"when without the database", metric("      when: geo.country.code == \"IT\"\n" + label + series), "metrics.custom.denials.when (line 6, column 13): geo is not available: the configuration has no enrichment.geo"},
		{"missing labels", metric(series), "metrics.custom.denials.labels (line 5, column 5): required"},
		{"no label", metric("      labels: {}\n" + series), "metrics.custom.denials.labels (line 6, column 15): expected at least one label"},
		{"labels not a mapping", metric("      labels: [rule]\n" + series), "metrics.custom.denials.labels (line 6, column 15): expected a mapping"},
		{"too many labels", metric("      labels: {" + manyLabels(MaxCustomMetricLabels+1) + "}\n" + series), "metrics.custom.denials.labels (line 6, column 15): more than 10 labels"},
		{"label name", metric("      labels:\n        Rule" + secret + ": decision.rule\n" + series), "metrics.custom.denials.labels (line 7, column 9): expected a name of lowercase letters, digits and underscores that starts with a letter, at most 63 characters"},
		{"long label name", metric("      labels:\n        " + strings.Repeat("l", MaxLabelNameLength+1) + ": decision.rule\n" + series), "metrics.custom.denials.labels (line 7, column 9): expected a name of lowercase letters, digits and underscores that starts with a letter, at most 63 characters"},
		{"reserved label name", metric("      labels:\n        rule: decision.rule\n        instance: decision.rule\n" + series), "metrics.custom.denials.labels (line 8, column 9): job, instance, le and quantile are reserved by Prometheus"},
		{"label not a string", metric("      labels:\n        rule: 1\n" + series), "metrics.custom.denials.labels (line 7, column 15): expected a string"},
		{"label error", metric("      labels:\n        rule: decision.rul\n" + series), "metrics.custom.denials.labels (line 7, column 23): undefined field 'rul'"},
		{"label not a string expression", metric("      labels:\n        rule: decision.enforced\n" + series), "metrics.custom.denials.labels (line 7, column 15): the expression must be a string, not bool"},
		{"label reads a secret header", metric("      labels:\n        key: request.headers[\"x-api-key\"]\n" + series + "secret_headers: [x-api-key]\n"), "metrics.custom.denials.labels (line 7, column 14): a custom metric cannot read a secret header"},
		{"label reads the headers", metric("      labels:\n        n: string(size(request.headers))\n" + series), "metrics.custom.denials.labels (line 7, column 24): a custom metric can read request.headers only by a literal name, such as request.headers[\"user-agent\"]"},
		{"label without the analysis", metric("      labels:\n        device: ua.device\n" + series), "metrics.custom.denials.labels (line 7, column 17): ua is not available: the configuration has no enrichment.user_agent"},
		{"missing max_series", metric(label), "metrics.custom.denials.max_series (line 5, column 5): required"},
		{"max_series zero", metric(label + "      max_series: 0\n"), "metrics.custom.denials.max_series (line 8, column 19): expected an integer from 1 to 100000"},
		{"max_series too large", metric(label + "      max_series: 100001\n"), "metrics.custom.denials.max_series (line 8, column 19): expected an integer from 1 to 100000"},
		{"max_series not an integer", metric(label + "      max_series: \"10\"\n"), "metrics.custom.denials.max_series (line 8, column 19): expected a decimal integer"},
		{"too many series", metric(label+"      max_series: 100000\n") + "    allows:\n" + label + "      max_series: 50001\n", "metrics.custom (line 5, column 5): the max_series of the metrics add up to more than 150000"},
		{"too many metrics", deny + "metrics:\n  custom: {" + manyMetrics(MaxCustomMetrics+1) + "}\n", "metrics.custom (line 4, column 11): more than 8 metrics"},
		// decision is read only in the expressions of a custom metric.
		{"decision in a rule", deny + "  rules:\n    - name: r\n      action: deny\n      when: request.host == \"x\" && decision.action == \"deny\"\n", "policy.rules[0].when (line 6, column 36): decision can be read only in the expressions of metrics.custom"},
		{"decision in an upstream header", deny + "upstream:\n  headers:\n    x-rule: decision.rule\n", "upstream.headers (line 5, column 13): decision can be read only in the expressions of metrics.custom"},
		{"decision in a decision field", deny + "log:\n  decision_fields:\n    rule_name: decision.rule\n", "log.decision_fields (line 5, column 16): decision can be read only in the expressions of metrics.custom"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := parse(t, tc.yaml, nil)
			if err == nil {
				t.Fatal("Parse succeeded")
			}
			if err.Error() != tc.want {
				t.Fatalf("error %q\nwant  %q", err, tc.want)
			}
			if strings.Contains(err.Error(), secret) {
				t.Fatal("the error repeats a configured value")
			}
		})
	}
}

// A label whose value can carry an attribute that clients choose is a
// warning, at the position of its expression; the expressions of the metrics
// read sets, databases and ua as the others do.
func TestCustomMetricWarnings(t *testing.T) {
	c := mustParse(t, `enrichment:
  geo:
    database: geo.mmdb
  asn:
    database: asn.mmdb
  user_agent: {}
sets:
  served_hosts:
    type: string
    values: [www.example.com]
  unused:
    type: cidr
    values: [192.0.2.0/24]
metrics:
  custom:
    geo_decisions:
      labels:
        host: request.host
        country: geo.country.code
        site: 'sets.served_hosts.contains(request.host) ? request.host : "other"'
        agent: request.headers["user-agent"]
      max_series: 5000
    clients:
      when: ua.is_bot
      labels:
        ip: 'decision.action == "deny" ? string(client.ip) : "allowed"'
        bot: ua.bot.name
      max_series: 100
policy:
  default_action: deny
`, nil)
	var got []string
	for _, w := range c.Warnings() {
		got = append(got, w.String())
	}
	want := []string{
		"sets.unused (line 11, column 3): the set is not used by any rule, upstream header, decision field or custom metric",
		"enrichment.asn (line 4, column 3): the database is not used by any rule, upstream header, decision field or custom metric",
		"metrics.custom.geo_decisions.labels.host (line 18, column 15): the label reads request.host, whose values clients choose: only max_series bounds its series",
		"metrics.custom.geo_decisions.labels.agent (line 21, column 16): the label reads request.headers, whose values clients choose: only max_series bounds its series",
		"metrics.custom.clients.labels.ip (line 26, column 13): the label reads client.ip, whose values clients choose: only max_series bounds its series",
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("warnings:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	// The warnings are in the order of the file.
	for i := 1; i < len(c.Warnings()); i++ {
		if a, b := c.Warnings()[i-1], c.Warnings()[i]; a.Line > b.Line || a.Line == b.Line && a.Column > b.Column {
			t.Errorf("%v before %v", a, b)
		}
	}
}
