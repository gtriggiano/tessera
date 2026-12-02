package expr

import (
	"errors"
	"strings"
	"testing"

	"github.com/gtriggiano/tessera/internal/enrichment"
	"github.com/gtriggiano/tessera/internal/sets"
)

// metricEnv returns an Env that declares the sets of testSets, a second set
// of strings, more_hosts, and an area set, stores, both databases and the
// analysis of the user-agent header.
func metricEnv(t *testing.T) (*sets.Store, *Env) {
	t.Helper()
	store, opts := testSets(t, sets.Fail)
	opts.Sets = append(opts.Sets, sets.Declaration{Name: "more_hosts", Type: sets.String, OnUnavailable: sets.Fail}, sets.Declaration{Name: "stores", Type: sets.Area, OnUnavailable: sets.Fail})
	opts.Databases = enrichment.Kinds
	opts.UserAgent = true
	opts.SecretHeaders = []string{"x-api-key"}
	return store, newEnv(t, opts)
}

// The attributes of decision read the outcome that SetDecision gives the
// Input; before it, a read fails.
func TestDecisionAttributes(t *testing.T) {
	env := newEnv(t, Options{})
	when, err := env.CompileMetricCondition(`decision.action == "deny" && !decision.enforced && decision.rule == "blocked" && decision.reason == "rule"`)
	if err != nil {
		t.Fatal(err)
	}
	label, err := env.CompileMetricLabel(`decision.action + "/" + string(decision.enforced) + "/" + decision.rule + "/" + decision.reason`)
	if err != nil {
		t.Fatal(err)
	}
	in := NewInput(sampleRequest("192.0.2.10"), nil, nil, nil)
	if _, err := when.Eval(in); cause(err) != CauseExpression {
		t.Errorf("before SetDecision: %v, want the cause expression", err)
	}
	in.SetDecision(Decision{Action: "deny", Enforced: false, Rule: "blocked", Reason: "rule"})
	if ok, err := when.Eval(in); !ok || err != nil {
		t.Errorf("when: %v, %v", ok, err)
	}
	if v, err := label.Eval(in); v != "deny/false/blocked/rule" || err != nil {
		t.Errorf("label: %q, %v", v, err)
	}
	// The outcome can change, as for each metric of one decision.
	in.SetDecision(Decision{Action: "allow", Enforced: true, Rule: "default", Reason: "default"})
	if v, err := label.Eval(in); v != "allow/true/default/default" || err != nil {
		t.Errorf("label: %q, %v", v, err)
	}
	if got := strings.Join(label.Attributes(), " "); got != "decision.action decision.enforced decision.reason decision.rule" {
		t.Errorf("attributes %q", got)
	}
}

// Only the expressions of a custom metric read decision: elsewhere, a read
// is an issue at the position of decision. An iteration variable of the same
// name is not decision.
func TestDecisionReads(t *testing.T) {
	env := newEnv(t, Options{})
	for _, tc := range []struct {
		compile      func(string) error
		text         string
		line, column int
	}{
		{func(s string) error { _, err := env.Compile(s); return err }, `request.host == "x" || decision.action == "deny"`, 1, 24},
		{func(s string) error { _, err := env.Compile(s); return err }, `has(decision.rule)`, 1, 5},
		{func(s string) error { _, err := env.CompileString(s); return err }, `decision.rule`, 1, 1},
		{func(s string) error { _, err := env.CompileDecisionField(s); return err }, "request.host +\n  decision.reason", 2, 3},
	} {
		err := tc.compile(tc.text)
		var ce *CompileError
		if !errors.As(err, &ce) || len(ce.Issues) == 0 {
			t.Errorf("%q: %v, want a *CompileError", tc.text, err)
			continue
		}
		if is := ce.Issues[0]; is.Line != tc.line || is.Column != tc.column || is.Message != errDecisionRead.Error() {
			t.Errorf("%q: %+v, want line %d, column %d: %s", tc.text, is, tc.line, tc.column, errDecisionRead)
		}
	}
	if _, err := env.Compile(`["deny"].exists(decision, decision == "deny")`); err != nil {
		t.Errorf("iteration variable: %v", err)
	}
	if _, err := env.CompileDecisionField(`["a"].map(decision, decision + "b")[0]`); err != nil {
		t.Errorf("iteration variable: %v", err)
	}
	if _, err := env.CompileMetricCondition(`has(decision.rule) && decision.reason != "error"`); err != nil {
		t.Errorf("metric condition: %v", err)
	}
}

// The expressions of a custom metric cannot make the reads that a decision
// field cannot make, with messages that name a custom metric.
func TestMetricExpressionReads(t *testing.T) {
	_, env := metricEnv(t)
	for _, tc := range []struct {
		text         string
		line, column int
		read         restriction
	}{
		{`request.query`, 1, 1, readQuery},
		{`request.headers[":path"]`, 1, 1, readQuery},
		{`request.headers["x-envoy-original-path"]`, 1, 1, readQuery},
		{`request.headers["authorization"]`, 1, 1, readSecret},
		{`request.headers["x-api-key"]`, 1, 1, readSecret},
		{`request.headers[request.host]`, 1, 1, readHeaders},
		{`[request][0].host`, 1, 2, readRequest},
	} {
		for kind, compile := range map[string]func(string) error{
			"label": func(s string) error { _, err := env.CompileMetricLabel(s); return err },
			"when":  func(s string) error { _, err := env.CompileMetricCondition(s + ` == ""`); return err },
		} {
			err := compile(tc.text)
			var ce *CompileError
			if !errors.As(err, &ce) || len(ce.Issues) == 0 {
				t.Errorf("%s %q: %v, want a *CompileError", kind, tc.text, err)
				continue
			}
			if is := ce.Issues[0]; is.Line != tc.line || is.Column != tc.column || is.Message != tc.read.message(metricSubject) {
				t.Errorf("%s %q: %+v, want line %d, column %d: %s", kind, tc.text, is, tc.line, tc.column, tc.read.message(metricSubject))
			}
		}
	}
	if !strings.HasPrefix(readQuery.message(metricSubject), "a custom metric ") {
		t.Errorf("message %q", readQuery.message(metricSubject))
	}
	// The types: a condition is a bool, a label a string.
	if _, err := env.CompileMetricLabel(`decision.enforced`); err == nil || !strings.Contains(err.Error(), "the expression must be a string, not bool") {
		t.Errorf("label of type bool: %v", err)
	}
	if _, err := env.CompileMetricCondition(`decision.rule`); err == nil || !strings.Contains(err.Error(), "the condition must be a bool, not string") {
		t.Errorf("condition of type string: %v", err)
	}
	// The cost limit of every expression.
	label, err := env.CompileMetricLabel(`request.headers["x-big"].matches("^(a|b)*c$") ? "y" : "n"`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := label.Eval(NewInput(largeRequest(), nil, nil, nil)); !errors.Is(err, ErrCostLimit) || cause(err) != CauseExpression {
		t.Errorf("cost limit: %v", err)
	}
}

// ClientChosen names the attribute whose values clients choose that the value
// of a label can carry, and nothing for a value that is bounded or that the
// analysis does not recognize.
func TestClientChosen(t *testing.T) {
	_, env := metricEnv(t)
	for text, want := range map[string]string{
		// Bounded.
		`"other"`:                     "",
		`geo.country.code`:            "",
		`geo.country.name`:            "",
		`geo.continent.code`:          "",
		`geo.continent.name`:          "",
		`geo.timezone`:                "",
		`decision.action`:             "",
		`decision.rule`:               "",
		`decision.reason`:             "",
		`string(decision.enforced)`:   "",
		`request.scheme`:              "",
		`ua.device`:                   "",
		`ua.bot.name`:                 "",
		`ua.browser.name`:             "",
		`ua.os.name`:                  "",
		`string(ua.is_bot)`:           "",
		`string(ua.browser.detected)`: "",
		`string(ua.os.detected)`:      "",
		`string(geo.found)`:           "",
		`geo.found ? geo.continent.code : "unknown"`:                                            "",
		`request.path.startsWith("/api/") ? "api" : "site"`:                                     "",
		`sets.hosts.contains(request.host) ? request.host : "other"`:                            "",
		`!sets.hosts.contains(request.host) ? "other" : request.host`:                           "",
		`request.method == "GET" && sets.hosts.contains(request.host) ? request.host : "other"`: "",
		`sets.asns.contains(asn.number) ? string(asn.number) : "other"`:                         "",
		`request.method in ["GET", "HEAD"] ? request.method : "other"`:                          "",
		`request.headers["x-tenant"] == "a" ? request.headers["x-tenant"] : "b"`:                "",
		// A disjunction bounds what both of its sides bound, when it is true;
		// a conjunction, when it is false; != bounds when it is false.
		`(sets.hosts.contains(request.host) || sets.more_hosts.contains(request.host)) ? request.host : "other"`: "",
		`request.host == "a.example.com" || request.host in ["b.example.com"] ? request.host : "other"`:          "",
		`!sets.hosts.contains(request.host) && !sets.more_hosts.contains(request.host) ? "other" : request.host`: "",
		`!(!sets.hosts.contains(request.host) && !sets.more_hosts.contains(request.host)) ? request.host : "x"`:  "",
		`request.host != "x.example.com" ? "other" : request.host`:                                               "",
		`"x.example.com" != request.host ? "other" : request.host`:                                               "",
		`request.host.endsWith(".shop.example.com") ? "*.shop.example.com" : "other"`:                            "",
		`geo.continent.code + "/" + geo.country.code`:                                                            "",
		// Chosen by clients.
		`request.host`:                  "request.host",
		`request.path`:                  "request.path",
		`request.method`:                "request.method",
		`request.id`:                    "request.id",
		`request.headers["user-agent"]`: "request.headers",
		`request.headers.accept`:        "request.headers",
		`string(client.ip)`:             "client.ip",
		`string(asn.number)`:            "asn.number",
		`asn.organization`:              "asn.organization",
		`geo.city`:                      "geo.city",
		`geo.postal_code`:               "geo.postal_code",
		`geo.subdivisions[0].code`:      "geo.subdivisions",
		`geo.subdivisions[size(geo.subdivisions) - 1].name`:                  "geo.subdivisions",
		`string(geo.location.lat)`:                                           "geo.location",
		`ua.browser.version`:                                                 "ua.browser.version",
		`string(ua.browser.major)`:                                           "ua.browser.major",
		`string(ua.os.minor)`:                                                "ua.os.minor",
		`ua.os.version`:                                                      "ua.os.version",
		`geo.found ? geo.city : "unknown"`:                                   "geo.city",
		`decision.action + ":" + request.path`:                               "request.path",
		`sets.hosts.contains(request.host) ? request.path : "other"`:         "request.path",
		`sets.hosts.contains(request.host) || true ? request.host : "other"`: "request.host",
		`!sets.hosts.contains(request.host) ? request.host : "other"`:        "request.host",
		// A set of networks or of areas does not bound its argument.
		`sets.office.contains(client.ip) ? string(client.ip) : "external"`:                    "client.ip",
		`sets.stores.contains(geo.location) ? string(geo.location.lat) : "elsewhere"`:         "geo.location",
		`(sets.hosts.contains(request.host) || request.path == "/") ? request.host : "other"`: "request.host",
		`!sets.hosts.contains(request.host) && request.path != "/" ? "other" : request.host`:  "request.host",
		`request.host != "x.example.com" ? request.host : "other"`:                            "request.host",
		// Not recognized: no warning.
		`ua.bot.description`:         "",
		`{"a": "b"}[request.host]`:   "",
		`string(client.ip.family())`: "",
		`["a", "b"].exists(h, h == request.host) ? request.host : "other"`: "request.host",
		`[request.host][0]`:          "",
		`string(size(request.path))`: "",
	} {
		label, err := env.CompileMetricLabel(text)
		if err != nil {
			t.Errorf("%s: %v", text, err)
			continue
		}
		if got := label.ClientChosen(); got != want {
			t.Errorf("%s: %q, want %q", text, got, want)
		}
	}
	// Another expression never names one.
	if s := mustCompileString(t, env, `request.host`); s.ClientChosen() != "" {
		t.Errorf("upstream header: %q", s.ClientChosen())
	}
}
