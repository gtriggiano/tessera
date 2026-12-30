package failuremodes

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

var repoRoot = filepath.Join("..", "..")

// page is the failure table that the documentation publishes.
const page = "docs/reference/failure-modes.md"

// header is the header of every table of the page.
const header = "| Situation | What tessera does | How to change it |"

// proof is what proves a row of the page: does, the first 8 hexadecimal
// digits of the SHA-256 of its "What tessera does" cell, read as its
// situation is, and the tests that prove what that cell says.
type proof struct {
	does  string
	tests []string
}

// proofs ties each row of the tables of the page, by its situation, to the
// tests that prove what the row says. The situation is the text of the first
// cell, with each link reduced to its text and \| read as |. A test is the
// directory of its package under internal/, then its name, as in
// engine.TestNoRuleMatches; a test behind a build tag, such as those of
// internal/e2e, counts too.
//
// A changed situation, or a changed "What tessera does" cell, must be written
// here again: check that its tests still prove the row, then write the new
// text or the new does, which the failure gives.
var proofs = map[string]proof{
	// Rules and conditions.
	"No rule decides the request": {
		does: "bbef9e14",
		tests: []string{
			"engine.TestNoRuleMatches",
		},
	},
	"The client address is not available": {
		does: "518eb2b9",
		tests: []string{
			"engine.TestClientAddressMissing",
			"expr.TestDatabasesWithoutClientAddress",
			"app.TestEvaluationErrorEvent",
		},
	},
	"A header that a condition reads is missing": {
		does: "63985696",
		tests: []string{
			"engine.TestExpressionError",
		},
	},
	"An expression fails: a conversion, an overflow, a division by zero": {
		does: "278555bb",
		tests: []string{
			"expr.TestErrorAbsorption",
			"engine.TestExpressionError",
		},
	},
	"An evaluation exceeds the cost limit": {
		does: "e80d8e15",
		tests: []string{
			"expr.TestCostLimit",
			"expr.TestMatchesStopsBeforeTheRegularExpression",
			"engine.TestExpressionError",
		},
	},

	// Sets.
	"A set file is missing, unreadable or invalid at startup, or has more entries than `max_entries`": {
		does: "e4f6a339",
		tests: []string{
			"cli.TestServeSets",
			"cli.TestConfigValidateSets",
			"app.TestLoadSets",
			"sets.TestCeilings",
		},
	},
	"A set file disappears, or cannot be read, after tessera loaded it": {
		does: "b81222f5",
		tests: []string{
			"app.TestFileSetRefresh",
			"source.TestRefreshFailures",
			"source.TestRefreshChangedAfterStat",
		},
	},
	"A set file changes to an invalid value or GeoJSON document, or to more entries than `max_entries`": {
		does: "ac22288d",
		tests: []string{
			"app.TestFileSetRefresh",
			"app.TestAreaSetRefresh",
			"source.TestRefreshFailures",
		},
	},
	"The last successful check of a set file is older than the set's `max_staleness`": {
		does: "11ecdc08",
		tests: []string{
			"app.TestStaleSet",
			"source.TestStaleAtTheMoment",
			"source.TestStaleAndAvailableAgain",
			"engine.TestSetUnavailable",
		},
	},

	// Databases.
	"A database is missing, unreadable, larger than 512 MiB or invalid at startup, or is a database of the other kind, such as an ASN file configured as `enrichment.geo`. A record of more than 16 subdivisions among those that tessera checks makes it invalid": {
		does: "e4f6a339",
		tests: []string{
			"cli.TestServeDatabases",
			"cli.TestSwappedDatabases",
			"app.TestLoadDatabases",
			"enrichment.TestCeiling",
			"enrichment.TestSubdivisionsCeiling",
		},
	},
	"A database disappears or cannot be read after tessera loaded it": {
		does: "a253c47a",
		tests: []string{
			"app.TestDatabaseRefresh",
			"source.TestRefreshDatabase",
		},
	},
	"A database is replaced with a file that is not a valid database, a database of the other kind, or a file larger than 512 MiB": {
		does: "3f598891",
		tests: []string{
			"app.TestDatabaseRefresh",
			"source.TestRefreshSwappedDatabase",
			"source.TestDatabaseCeiling",
		},
	},
	"A database is replaced with a valid one": {
		does: "0075d0da",
		tests: []string{
			"app.TestDatabaseRefresh",
			"engine.TestDatabasesReplacedDuringDecisions",
		},
	},
	"The client address is not in a database": {
		does: "4978ba13",
		tests: []string{
			"expr.TestGeoAndASN",
		},
	},
	"tessera cannot read the database record of the client address: the record is corrupt, its fields have other types than in the schema, or it has more than 16 subdivisions": {
		does: "7c584624",
		tests: []string{
			"engine.TestDatabaseError",
			"app.TestServeDatabaseError",
			"enrichment.TestLookupErrors",
			"expr.TestTooManySubdivisions",
		},
	},
	"A condition reads `geo.location` and the record has no location, or an item of `geo.subdivisions` beyond the end of the list": {
		does: "31458d21",
		tests: []string{
			"expr.TestGeoAndASN",
		},
	},
	"A condition looks `geo.location` up in an area set, and the record has no location": {
		does: "36a2347a",
		tests: []string{
			"expr.TestAreaContains",
			"expr.TestAreaUnavailable",
		},
	},

	// The certificate of the gRPC listener.
	"A file of `server.tls` is missing, unreadable, larger than 1 MiB or invalid at startup, or the key does not match the certificate": {
		does: "e4f6a339",
		tests: []string{
			"cli.TestServeTLSCertificate",
			"cli.TestConfigValidateTLS",
			"app.TestLoadCertificate",
		},
	},
	"The certificate has expired, or is not valid yet, at startup": {
		does: "9f025ea8",
		tests: []string{
			"app.TestCertificateValidityWarnings",
			"cli.TestServeExpiredCertificate",
		},
	},
	"A file of `server.tls` changes to invalid content, disappears or cannot be read after the startup": {
		does: "dcdea621",
		tests: []string{
			"app.TestCertificateRotation",
			"app.TestCertificateChangedAfterStat",
		},
	},
	"The files of `server.tls` change to a valid certificate": {
		does: "91058c4a",
		tests: []string{
			"app.TestCertificateRotation",
		},
	},
	"The volume of the files of `server.tls` is slow, or does not answer": {
		does: "e0ea233e",
		tests: []string{
			"app.TestCertificateReadTimeout",
		},
	},
	"The certificate in use expires while tessera runs": {
		does: "263212c0",
		tests: []string{
			"app.TestCertificateExpiresWhileServing",
		},
	},
	"A client fails its TLS handshake: no TLS, a version below `server.tls.min_version`, no valid client certificate, or a certificate of tessera that it refuses": {
		does: "b8adcc67",
		tests: []string{
			"app.TestServeTLS",
			"app.TestServeTLSMinVersion",
			"app.TestServeMutualTLS",
			"app.TestCertificateExpiresWhileServing",
			"extauthz.TestTLSHandshakes",
		},
	},

	// The user-agent header.
	"The `user-agent` header is missing or empty": {
		does: "d1e71d8f",
		tests: []string{
			"expr.TestUserAgentWithoutHeader",
			"useragent.TestEmptyHeader",
		},
	},

	// Upstream headers and decision fields.
	"An upstream header cannot be computed: its expression fails, or gives a value longer than 4096 bytes, with an ASCII control character other than the horizontal tab, or not valid UTF-8": {
		does: "6b370b2c",
		tests: []string{
			"engine.TestUpstreamHeaders",
			"engine.TestUpstreamHeaderFailures",
			"app.TestServeUpstreamHeadersAndDecisionFields",
		},
	},
	"A decision field cannot be computed: its expression fails": {
		does: "1a90735d",
		tests: []string{
			"engine.TestDecisionFields",
			"app.TestServeUpstreamHeadersAndDecisionFields",
		},
	},

	// Custom metrics.
	"A label of a custom metric cannot be computed: its expression fails or gives a string that is not valid UTF-8": {
		does: "f12e6a9c",
		tests: []string{
			"engine.TestMetrics",
			"custommetrics.TestCount",
			"cli.TestEvalMetrics",
		},
	},
	"A label of a custom metric gives an empty string": {
		does: "41f67706",
		tests: []string{
			"engine.TestMetrics",
			"custommetrics.TestCount",
			"cli.TestEvalMetrics",
		},
	},
	"The `when` of a custom metric cannot be evaluated": {
		does: "815ceedd",
		tests: []string{
			"engine.TestMetricConditionFails",
			"custommetrics.TestIndeterminateCondition",
			"app.TestServeCustomMetrics",
		},
	},
	"A custom metric has its `max_series` series, and a decision has a new combination of label values": {
		does: "c584022c",
		tests: []string{
			"custommetrics.TestCeilingThroughTheWorkers",
			"custommetrics.TestCeilingUnderConcurrency",
			"app.TestServeCustomMetrics",
			"telemetry.TestCustomMetricReports",
		},
	},
	"The custom metrics queue is full, as when the processors are saturated": {
		does: "cb902857",
		tests: []string{
			"custommetrics.TestFullQueue",
			"telemetry.TestCustomMetricReports",
		},
	},

	// Failures inside tessera.
	"tessera fails while it evaluates a condition, an upstream header, a decision field or a custom metric expression": {
		does: "4dce9ce5",
		tests: []string{
			"engine.TestPanicDuringEvaluation",
			"engine.TestUpstreamHeaderFailures",
			"engine.TestDecisionFields",
			"engine.TestMetricPanics",
			"telemetry.TestPanicReports",
		},
	},
	"tessera fails elsewhere while it handles a call": {
		does: "995b1c0a",
		tests: []string{
			"extauthz.TestCheckRecoversPanics",
			"app.TestPanicOutsideAConditionFailsTheCall",
		},
	},
	"tessera fails elsewhere while it counts a decision in the custom metrics": {
		does: "1fa338a6",
		tests: []string{
			"custommetrics.TestWorkerPanic",
		},
	},
	"tessera fails while it reads a set file, at startup or after a change": {
		does: "79f03fa3",
		tests: []string{
			"sets.TestReadPanic",
			"source.TestParserPanic",
		},
	},

	// Modes, overload and Envoy.
	"A rule is in audit mode": {
		does: "81bb6e6f",
		tests: []string{
			"engine.TestRuleInAuditMode",
		},
	},
	"The policy is in audit mode": {
		does: "0c6b1c8d",
		tests: []string{
			"engine.TestPolicyInAuditMode",
			"extauthz.TestCheckAnswersTheDecision",
			"app.TestServeDecidesWithTheRules",
			"telemetry.TestDecisionEventFields",
			"metrics.TestDecisionSeries",
			"e2e.TestEnvoyRules",
		},
	},
	"Standard output is slow or blocked": {
		does: "21733f38",
		tests: []string{
			"app.TestBlockedOutputDoesNotBlockChecks",
			"telemetry.TestDropsWhenTheQueueIsFull",
		},
	},
	"Too many concurrent calls on a connection from Envoy": {
		does: "316d77a8",
		tests: []string{
			"extauthz.TestMaxConcurrentStreams",
			"extauthz.TestMaxConcurrentStreamsRefusesTheNextCall",
		},
	},
	"Too many connections from Envoy": {
		does: "2536ebee",
		tests: []string{
			"extauthz.TestMaxConnections",
			"app.TestMaxConnections",
		},
	},
	// TestEnvoy stops tessera, and pauses it past the timeout of the filter.
	// A call that tessera ends with an error is not run through Envoy: the
	// tests of extauthz and app prove the errors that tessera answers.
	"tessera is unreachable, too slow, or answers with an error": {
		does: "1e626bea",
		tests: []string{
			"e2e.TestEnvoy",
		},
	},
}

// TestFailureModes fails when a row of the failure table has no test in
// proofs, when its "What tessera does" cell has changed, when proofs names a
// test that does not exist, and when proofs names a situation that the page
// no longer has.
func TestFailureModes(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(repoRoot, filepath.FromSlash(page)))
	if err != nil {
		t.Fatal(err)
	}
	for _, problem := range check(string(data), proofs, testsOf) {
		t.Error(problem)
	}
}

// TestFailureModeProblems shows that check finds each kind of problem.
func TestFailureModeProblems(t *testing.T) {
	tests := func(pkg string) (map[string]bool, error) {
		if pkg != "engine" {
			return nil, fs.ErrNotExist
		}
		return map[string]bool{"TestA": true, "TestB": true}, nil
	}
	x, z := digest("x"), digest("z")
	table := header + "\n| --- | --- | --- |\n"
	for _, tc := range []struct {
		name, page string
		proofs     map[string]proof
		want       []string
	}{
		{"proven", "# Page\n\n" + table + "| A [`key`](./configuration.md#key) is `a \\|\\| b` | [x](./x.md) | y |\n| B | x | y |\n", map[string]proof{"A `key` is `a || b`": {x, []string{"engine.TestA"}}, "B": {x, []string{"engine.TestA", "engine.TestB"}}}, nil},
		{"row without a test", table + "| A | x | y |\n| B | x | y |\n", map[string]proof{"A": {x, []string{"engine.TestA"}}}, []string{`row "B" has no test in proofs: add the tests that prove it, with does: "` + x + `"`}},
		{"row with an empty list", table + "| A | x | y |\n", map[string]proof{"A": {x, nil}}, []string{`row "A" has no test in proofs: add the tests that prove it, with does: "` + x + `"`}},
		{"what tessera does changed", table + "| A | z | y |\n", map[string]proof{"A": {x, []string{"engine.TestA"}}}, []string{`row "A": its "What tessera does" cell changed: check that its tests prove the new text, then write does: "` + z + `" in proofs`}},
		{"row of two cells", table + "| A | x |\n", map[string]proof{"A": {x, []string{"engine.TestA"}}}, []string{`row "A": 2 cells, want 3`}},
		{"situation not in the page", table + "| A | x | y |\n", map[string]proof{"A": {x, []string{"engine.TestA"}}, "Old": {x, []string{"engine.TestA"}}}, []string{`proofs: "Old" is not a situation of the page: write the text of its row again, or remove it`}},
		{"test that does not exist", table + "| A | x | y |\n", map[string]proof{"A": {x, []string{"engine.TestC"}}}, []string{`proofs: "A": engine.TestC is not a test function of internal/engine`}},
		{"package that does not exist", table + "| A | x | y |\n", map[string]proof{"A": {x, []string{"nowhere.TestA"}}}, []string{`proofs: "A": nowhere.TestA: internal/nowhere: file does not exist`}},
		{"not a test", table + "| A | x | y |\n", map[string]proof{"A": {x, []string{"TestA", "engine.helper", "engine.Test", "engine.Testa"}}}, []string{`proofs: "A": TestA is not <package>.Test<Name>`, `proofs: "A": engine.helper is not <package>.Test<Name>`, `proofs: "A": engine.Test is not <package>.Test<Name>`, `proofs: "A": engine.Testa is not <package>.Test<Name>`}},
		{"the same test twice", table + "| A | x | y |\n", map[string]proof{"A": {x, []string{"engine.TestA", "engine.TestA"}}}, []string{`proofs: "A": engine.TestA twice`}},
		{"the same situation twice", table + "| A | x | y |\n| A | z | y |\n", map[string]proof{"A": {x, []string{"engine.TestA"}}}, []string{`row "A": the same situation twice`}},
		{"another header", "| Case | What tessera does | How to change it |\n| --- | --- | --- |\n| A | x | y |\n", map[string]proof{"A": {x, []string{"engine.TestA"}}}, []string{"a table whose header is not " + header}},
		{"no table", "# Page\n", nil, []string{"no table"}},
		{"a table in a code block", table + "| A | x | y |\n\n```md\n| Case | x |\n| --- | --- |\n```\n", map[string]proof{"A": {x, []string{"engine.TestA"}}}, nil},
		{"a fence of four backticks", table + "| A | x | y |\n\n````md\n```\n| Case | x |\n```\n| --- | --- |\n````\n", map[string]proof{"A": {x, []string{"engine.TestA"}}}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := check(tc.page, tc.proofs, tests); !slices.Equal(got, tc.want) {
				t.Errorf("problems:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(tc.want, "\n"))
			}
		})
	}
}

// TestTestFunctions shows that testsIn reads only the test functions that go
// test runs.
func TestTestFunctions(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("a_test.go", `//go:build e2e

package a

import "testing"

func TestTagged(t *testing.T) {}
func TestUnnamed(*testing.T)  {}
func Test2Digits(t *testing.T) {}
func TestMain(m *testing.M)    {}
func Test(t *testing.T)        {}
func Testlower(t *testing.T)   {}
func TestTwo(t *testing.T, n int) {}
func TestTB(t testing.TB)      {}
func TestValue(t testing.T)    {}
func helper(t *testing.T)      {}

type s struct{}

func (s) TestMethod(t *testing.T) {}
`)
	write("a.go", "package a\n\nimport \"testing\"\n\nfunc TestNotInATestFile(t *testing.T) {}\n")
	got, err := testsIn(dir)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"Test2Digits", "TestTagged", "TestUnnamed"}; !slices.Equal(slices.Sorted(maps.Keys(got)), want) {
		t.Errorf("tests %v, want %v", slices.Sorted(maps.Keys(got)), want)
	}
}

var (
	linkRE = regexp.MustCompile(`\[([^\]]*)\]\([^)\s]*\)`)
	testRE = regexp.MustCompile(`^([a-z0-9]+(?:/[a-z0-9]+)*)\.(Test[A-Z0-9][A-Za-z0-9_]*)$`)
)

// check returns the problems of the tables of page against proofs. tests
// returns the names of the test functions of a package, by its directory
// under internal/.
func check(page string, proofs map[string]proof, tests func(pkg string) (map[string]bool, error)) []string {
	var problems []string
	situations := map[string]bool{}
	tables := 0
	fence, inTable, headerRow := "", false, false
	for line := range strings.Lines(page) {
		line = strings.TrimSpace(line)
		if marker := fenceMarker(line); marker != "" && (fence == "" || strings.HasPrefix(marker, fence) && marker == line) {
			// A fence opens with three or more backticks or tildes, and
			// closes with as many of the same, at least, and nothing else.
			if fence == "" {
				fence = marker
			} else {
				fence = ""
			}
			inTable = false
			continue
		}
		if fence != "" || !strings.HasPrefix(line, "|") {
			inTable = false
			continue
		}
		if !inTable {
			inTable, headerRow = true, true
			tables++
			if line != header {
				problems = append(problems, "a table whose header is not "+header)
			}
			continue
		}
		if headerRow {
			// The delimiter row.
			headerRow = false
			continue
		}
		c := cells(line)
		situation := linkRE.ReplaceAllString(c[0], "$1")
		if situations[situation] {
			problems = append(problems, "row "+strconv.Quote(situation)+": the same situation twice")
			continue
		}
		situations[situation] = true
		if len(c) != 3 {
			problems = append(problems, fmt.Sprintf("row %q: %d cells, want 3", situation, len(c)))
			continue
		}
		does := digest(linkRE.ReplaceAllString(c[1], "$1"))
		switch p, ok := proofs[situation]; {
		case !ok || len(p.tests) == 0:
			problems = append(problems, "row "+strconv.Quote(situation)+` has no test in proofs: add the tests that prove it, with does: "`+does+`"`)
		case p.does != does:
			problems = append(problems, "row "+strconv.Quote(situation)+`: its "What tessera does" cell changed: check that its tests prove the new text, then write does: "`+does+`" in proofs`)
		}
	}
	if tables == 0 {
		problems = append(problems, "no table")
	}

	type packageTests struct {
		names map[string]bool
		err   error
	}
	known := map[string]packageTests{}
	for _, situation := range slices.Sorted(maps.Keys(proofs)) {
		if !situations[situation] {
			problems = append(problems, "proofs: "+strconv.Quote(situation)+" is not a situation of the page: write the text of its row again, or remove it")
		}
		seen := map[string]bool{}
		for _, test := range proofs[situation].tests {
			at := "proofs: " + strconv.Quote(situation) + ": " + test
			m := testRE.FindStringSubmatch(test)
			switch {
			case m == nil:
				problems = append(problems, at+" is not <package>.Test<Name>")
				continue
			case seen[test]:
				problems = append(problems, at+" twice")
				continue
			}
			seen[test] = true
			p, ok := known[m[1]]
			if !ok {
				p.names, p.err = tests(m[1])
				known[m[1]] = p
			}
			switch {
			case p.err != nil:
				problems = append(problems, at+": internal/"+m[1]+": "+p.err.Error())
			case !p.names[m[2]]:
				problems = append(problems, at+" is not a test function of internal/"+m[1])
			}
		}
	}
	return problems
}

// fenceMarker returns the run of backticks or tildes that starts line, when
// it has three or more, as a fence of code does.
func fenceMarker(line string) string {
	if !strings.HasPrefix(line, "```") && !strings.HasPrefix(line, "~~~") {
		return ""
	}
	n := len(line) - len(strings.TrimLeft(line, line[:1]))
	return line[:n]
}

// digest returns the first 8 hexadecimal digits of the SHA-256 of text.
func digest(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:4])
}

// cells splits a row of a table at its pipes, except \|, which it reads as |.
func cells(row string) []string {
	row = strings.TrimSuffix(strings.TrimPrefix(row, "|"), "|")
	var out []string
	var b strings.Builder
	for i := 0; i < len(row); i++ {
		switch {
		case row[i] == '\\' && i+1 < len(row) && row[i+1] == '|':
			b.WriteByte('|')
			i++
		case row[i] == '|':
			out = append(out, strings.TrimSpace(b.String()))
			b.Reset()
		default:
			b.WriteByte(row[i])
		}
	}
	return append(out, strings.TrimSpace(b.String()))
}

// testsOf returns the names of the test functions of internal/<pkg>.
func testsOf(pkg string) (map[string]bool, error) {
	return testsIn(filepath.Join(repoRoot, "internal", filepath.FromSlash(pkg)))
}

// testsIn returns the names of the test functions that the _test.go files of
// dir declare, whatever their build tags: the functions without a receiver
// named Test followed by an uppercase letter or a digit, other than TestMain,
// whose only parameter is a *testing.T.
func testsIn(dir string) (map[string]bool, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fs.ErrNotExist
		}
		return nil, err
	}
	names := map[string]bool{}
	fset := token.NewFileSet()
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, filepath.Join(dir, e.Name()), nil, parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		for _, decl := range f.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil && isTest(fn) {
				names[fn.Name.Name] = true
			}
		}
	}
	return names, nil
}

// isTest reports whether fn is a test function that go test runs.
func isTest(fn *ast.FuncDecl) bool {
	name := fn.Name.Name
	if name == "TestMain" || !testNameRE.MatchString(name) {
		return false
	}
	params := fn.Type.Params.List
	if len(params) != 1 || len(params[0].Names) > 1 {
		return false
	}
	star, ok := params[0].Type.(*ast.StarExpr)
	if !ok {
		return false
	}
	sel, ok := star.X.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	return ok && pkg.Name == "testing" && sel.Sel.Name == "T"
}

var testNameRE = regexp.MustCompile(`^Test[A-Z0-9]`)
