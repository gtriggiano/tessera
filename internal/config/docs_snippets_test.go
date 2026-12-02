package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/gtriggiano/tessera/internal/mmdbtest"
	"github.com/gtriggiano/tessera/internal/sets"
	"github.com/gtriggiano/tessera/internal/source"
)

// configSnippetInfo is the fence info string of a tessera configuration
// snippet in the documentation.
const configSnippetInfo = "yaml [config.yaml]"

var (
	repoRoot    = filepath.Join("..", "..")
	examplesDir = filepath.Join(repoRoot, "docs", "examples")
)

type configSnippet struct {
	line    int // line of the opening fence, from 1
	content string
}

// extractConfigSnippets returns the fenced code blocks of a Markdown document
// whose info string is exactly configSnippetInfo. A fence is three or more
// backticks or tildes, possibly indented (inside a list item), and is closed by
// a line of the same character at least as long; an unclosed fence runs to the
// end of the document. Content lines lose up to as much indentation as the
// opening fence has. Anything inside a fence, other fences included, is content.
//
// misplaced lists the lines, outside any fence, that mention [config.yaml]
// without opening a snippet (a fence with highlights or other modifiers, a
// fence inside a block quote, or prose), and the YAML fences without a title.
// Such a block would escape validation.
func extractConfigSnippets(markdown string) (snippets []configSnippet, misplaced []int) {
	lines := strings.Split(strings.ReplaceAll(markdown, "\r\n", "\n"), "\n")
	for i := 0; i < len(lines); i++ {
		indent, marker, length, info, ok := openingFence(lines[i])
		language := info
		if end := strings.IndexAny(language, " {:["); end >= 0 {
			language = language[:end]
		}
		untitled := ok && (language == "yaml" || language == "yml") && !strings.Contains(info, "[")
		if untitled || (!ok || info != configSnippetInfo) && strings.Contains(lines[i], "[config.yaml]") {
			misplaced = append(misplaced, i+1)
		}
		if !ok {
			continue
		}
		start := i
		var body []string
		for i++; i < len(lines) && !closingFence(lines[i], marker, length); i++ {
			line := lines[i]
			for n := 0; n < indent && strings.HasPrefix(line, " "); n++ {
				line = line[1:]
			}
			body = append(body, line)
		}
		if info == configSnippetInfo {
			snippets = append(snippets, configSnippet{line: start + 1, content: strings.Join(body, "\n") + "\n"})
		}
	}
	return snippets, misplaced
}

func openingFence(line string) (indent int, marker byte, length int, info string, ok bool) {
	text := strings.TrimLeft(line, " ")
	if text == "" || (text[0] != '`' && text[0] != '~') {
		return 0, 0, 0, "", false
	}
	marker = text[0]
	for length < len(text) && text[length] == marker {
		length++
	}
	info = strings.TrimSpace(text[length:])
	if length < 3 || (marker == '`' && strings.Contains(info, "`")) {
		return 0, 0, 0, "", false
	}
	return len(line) - len(text), marker, length, info, true
}

func closingFence(line string, marker byte, length int) bool {
	text := strings.TrimLeft(line, " ")
	n := 0
	for n < len(text) && text[n] == marker {
		n++
	}
	return n >= length && strings.TrimSpace(text[n:]) == ""
}

// completeConfigSnippet turns a snippet into a whole configuration: it adds
// policy.default_action (merged into an existing policy mapping) when it is
// missing. Everything else is left for Parse to judge.
func completeConfigSnippet(snippet string) ([]byte, error) {
	decoder := yaml.NewDecoder(strings.NewReader(snippet))
	var doc yaml.Node
	if err := decoder.Decode(&doc); err != nil {
		return nil, fmt.Errorf("snippet: invalid YAML: %w", err)
	}
	var extra yaml.Node
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return nil, errors.New("snippet: exactly one YAML document required")
	}
	if len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, errors.New("snippet: expected a YAML mapping")
	}
	root := doc.Content[0]
	str := func(value string) *yaml.Node { return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value} }
	policy := mappingValue(root, "policy")
	if policy == nil {
		policy = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		root.Content = append(root.Content, str("policy"), policy)
	}
	if policy.Kind == yaml.MappingNode && mappingValue(policy, "default_action") == nil {
		policy.Content = append([]*yaml.Node{str("default_action"), str(ActionDeny)}, policy.Content...)
	}
	return yaml.Marshal(&doc)
}

func mappingValue(mapping *yaml.Node, key string) *yaml.Node {
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value == key {
			return mapping.Content[i+1]
		}
	}
	return nil
}

// parseConfigSnippet completes a snippet and parses it, with every
// environment variable unset: a snippet that reads one gives it a default. It
// returns the completed YAML for diagnostics.
func parseConfigSnippet(snippet string) (*Config, []byte, error) {
	data, err := completeConfigSnippet(snippet)
	if err != nil {
		return nil, nil, err
	}
	c, err := Parse(data, nil)
	return c, data, err
}

// docsConfigSnippets returns the configuration snippets of every page under
// docs/, keyed by file and line, and reports the misplaced ones.
func docsConfigSnippets(t *testing.T) map[string]string {
	t.Helper()
	found := map[string]string{}
	err := filepath.WalkDir(filepath.Join(repoRoot, "docs"), func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			switch entry.Name() {
			case "node_modules", ".vitepress", "public":
				return filepath.SkipDir
			}
			return nil
		}
		if filepath.Ext(path) != ".md" {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		name, err := filepath.Rel(repoRoot, path)
		if err != nil {
			return err
		}
		snippets, misplaced := extractConfigSnippets(string(data))
		for _, line := range misplaced {
			t.Errorf("%s:%d: a tessera configuration needs a fence with exactly ```yaml [config.yaml] (not in a blockquote, no line highlights or other modifiers), and other YAML a fence with another title, such as ```yaml [envoy.yaml]", filepath.ToSlash(name), line)
		}
		for _, snippet := range snippets {
			found[fmt.Sprintf("%s:%d", filepath.ToSlash(name), snippet.line)] = snippet.content
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	// The reference pages contain snippets: finding none means the walk or
	// the extraction is broken, not that there is nothing to check.
	if len(found) == 0 {
		t.Fatal("no configuration snippets found under docs/")
	}
	return found
}

func TestDocsConfigSnippets(t *testing.T) {
	for where, snippet := range docsConfigSnippets(t) {
		_, completed, err := parseConfigSnippet(snippet)
		if err == nil {
			continue
		}
		if completed == nil {
			t.Errorf("%s: %v", where, err)
			continue
		}
		// Parse reports lines of the completed configuration.
		var numbered strings.Builder
		for i, line := range strings.Split(strings.TrimSuffix(string(completed), "\n"), "\n") {
			fmt.Fprintf(&numbered, "%4d  %s\n", i+1, line)
		}
		t.Errorf("%s: %v\ncompleted configuration:\n%s", where, err, numbered.String())
	}
}

// exampleSchemaDirective is the first line of every example: it points an
// editor at the schema of the working tree, and the documentation build
// replaces the path with the address of the published schema.
const exampleSchemaDirective = "# yaml-language-server: $schema=../public/config.schema.json"

// exampleDatabases are the databases of docs/examples/, written from the
// example data of mmdbtest, in the documentation ranges.
var exampleDatabases = map[string]func() *mmdbtest.Writer{
	"geo.mmdb": func() *mmdbtest.Writer { return mmdbtest.CityDatabase(6) },
	"asn.mmdb": mmdbtest.ASNDatabase,
}

// TestExampleDatabases fails when a database of docs/examples/ differs from
// the one that the example data gives: regenerate them with
//
//	go test ./internal/config -run TestExampleDatabases -update
func TestExampleDatabases(t *testing.T) {
	for name, writer := range exampleDatabases {
		want, err := writer().Bytes()
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(examplesDir, name)
		if *update {
			if err := os.WriteFile(path, want, 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		got, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("%s differs from the example data (%v): regenerate it with\n\tgo test ./internal/config -run TestExampleDatabases -update", filepath.ToSlash(path), err)
		}
	}
}

// TestRepositoryExamples loads every .yaml file in docs/examples/ as a
// complete configuration, with every environment variable unset, and reads
// the file of each of its sets and each of its databases, as tessera serve
// does. A .txt file is the file of a set, a .geojson file that of an area
// set, and a .mmdb file a database, which an example reads.
func TestRepositoryExamples(t *testing.T) {
	files, err := filepath.Glob(filepath.Join(examplesDir, "*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("no file in docs/examples/")
	}
	read := map[string]bool{}
	for _, file := range files {
		if strings.HasPrefix(filepath.Base(file), ".") {
			continue // Such as the .DS_Store of macOS, which Git ignores.
		}
		if exampleDataFile(file) {
			continue // The file of a set or a database, read with its example.
		}
		if file == kubernetesDir {
			continue // The Kubernetes examples: TestKubernetesConfigurations.
		}
		t.Run(filepath.Base(file), func(t *testing.T) {
			if filepath.Ext(file) != ".yaml" {
				t.Fatal("docs/examples/ holds complete configurations, as .yaml files, the files of their sets, as .txt files or, for area sets, .geojson files, their databases, as .mmdb files, and the Kubernetes examples, in kubernetes/")
			}
			data, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			if first, _, _ := strings.Cut(string(data), "\n"); first != exampleSchemaDirective {
				t.Errorf("the first line must be %s", exampleSchemaDirective)
			}
			c, err := Load(file, nil)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := c.Redacted(); err != nil {
				t.Fatal(err)
			}
			for name, s := range c.Sets {
				if s.File == "" {
					continue
				}
				if _, _, err := source.ReadFile(s.File, sets.Type(s.Type), s.MaxEntries); err != nil {
					t.Errorf("sets.%s.file: %v", name, err)
				}
				read[s.File] = true
			}
			for _, k := range c.DatabaseKinds() {
				path := c.Enrichment.Database(k).Database
				if _, _, err := source.ReadDatabase(path, k); err != nil {
					t.Errorf("enrichment.%s.database: %v", k, err)
				}
				read[path] = true
			}
		})
	}
	for _, file := range files {
		if abs, err := filepath.Abs(file); err == nil && exampleDataFile(file) && !read[abs] {
			t.Errorf("%s: no example reads this file", filepath.Base(file))
		}
	}
}

// kubernetesDir holds the Kubernetes examples: in each directory, a
// kustomization.yaml whose configMapGenerator makes the ConfigMap of the
// tessera configuration from a file config.yaml.
var kubernetesDir = filepath.Join(examplesDir, "kubernetes")

// kubernetesConfigurations returns the tessera configurations of the
// Kubernetes examples: the files that a configMapGenerator of a
// kustomization.yaml in kubernetesDir puts in a ConfigMap as config.yaml,
// the key that the image reads. Each kustomization.yaml has exactly one.
func kubernetesConfigurations(t *testing.T) []string {
	t.Helper()
	kustomizations, err := filepath.Glob(filepath.Join(kubernetesDir, "*", "kustomization.yaml"))
	if err != nil || len(kustomizations) == 0 {
		t.Fatalf("no kustomization.yaml in %s: %v", kubernetesDir, err)
	}
	var files []string
	for _, kustomization := range kustomizations {
		data, err := os.ReadFile(kustomization)
		if err != nil {
			t.Fatal(err)
		}
		var k struct {
			ConfigMapGenerator []struct {
				Files []string `yaml:"files"`
			} `yaml:"configMapGenerator"`
		}
		if err := yaml.Unmarshal(data, &k); err != nil {
			t.Fatalf("%s: %v", kustomization, err)
		}
		found := 0
		for _, g := range k.ConfigMapGenerator {
			for _, f := range g.Files {
				// A file is path, or key=path.
				key, path, ok := strings.Cut(f, "=")
				if !ok {
					key, path = filepath.Base(f), f
				}
				if key == "config.yaml" {
					files = append(files, filepath.Join(filepath.Dir(kustomization), filepath.FromSlash(path)))
					found++
				}
			}
		}
		if found != 1 {
			name, _ := filepath.Rel(repoRoot, kustomization)
			t.Errorf("%s: %d configMapGenerator files are config.yaml, want 1: the tessera configuration of the example", filepath.ToSlash(name), found)
		}
	}
	return files
}

// TestKubernetesConfigurations loads the tessera configuration of each
// Kubernetes example, with every environment variable unset: a manifest
// whose configuration tessera rejects fails. The files of the databases are
// paths in the pod, which make test-k8s reads in the cluster. A ConfigMap
// written in a manifest, with a config.yaml of its own, is checked too.
func TestKubernetesConfigurations(t *testing.T) {
	files := kubernetesConfigurations(t)
	if len(files) == 0 {
		t.Fatal("no kustomization.yaml in docs/examples/kubernetes/ makes a ConfigMap with a config.yaml")
	}
	schema, err := filepath.Abs(filepath.Join(repoRoot, "docs", "public", "config.schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	configurations := map[string]bool{}
	for _, file := range files {
		configurations[file] = true
		name, _ := filepath.Rel(repoRoot, file)
		t.Run(filepath.ToSlash(name), func(t *testing.T) {
			data, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			dir, err := filepath.Abs(filepath.Dir(file))
			if err != nil {
				t.Fatal(err)
			}
			relative, err := filepath.Rel(dir, schema)
			if err != nil {
				t.Fatal(err)
			}
			directive := "# yaml-language-server: $schema=" + filepath.ToSlash(relative)
			if first, _, _ := strings.Cut(string(data), "\n"); first != directive {
				t.Errorf("the first line must be %s", directive)
			}
			c, err := Load(file, nil)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := c.Redacted(); err != nil {
				t.Fatal(err)
			}
		})
	}
	err = filepath.WalkDir(kubernetesDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Ext(path) != ".yaml" || configurations[path] {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		decoder := yaml.NewDecoder(bytes.NewReader(data))
		for {
			var object struct {
				Kind string            `yaml:"kind"`
				Data map[string]string `yaml:"data"`
			}
			if err := decoder.Decode(&object); errors.Is(err, io.EOF) {
				return nil
			} else if err != nil {
				return fmt.Errorf("%s: %w", path, err)
			}
			if config, ok := object.Data["config.yaml"]; ok && object.Kind == "ConfigMap" {
				if _, err := Parse([]byte(config), nil); err != nil {
					t.Errorf("%s: the config.yaml of a ConfigMap: %v", path, err)
				}
			}
		}
	})
	if err != nil {
		t.Fatal(err)
	}
}

// exampleDataFile reports whether file, in docs/examples/, is the file of a
// set or of a database.
func exampleDataFile(file string) bool {
	switch filepath.Ext(file) {
	case ".txt", ".geojson", ".mmdb":
		return true
	}
	return false
}

func TestExtractConfigSnippets(t *testing.T) {
	// ^ stands for a backtick, which a Go raw string cannot hold.
	markdown := strings.ReplaceAll(`# Sample

^^^yaml [config.yaml]
log:
  level: debug
^^^

~~~ yaml [config.yaml]
admin: {}
^^^
~~~

^^^^md
^^^yaml [config.yaml]
inside: a longer fence
^^^
^^^^

^^^yaml
plain: yaml
^^^

^^^yaml [envoy.yaml]
static_resources: {}
^^^

1. A step:

   ^^^yaml [config.yaml]
   server:
     listen: ":9001"
   ^^^

^^^^yaml [config.yaml]
policy:
  default_action: allow
^^^
^^^^^
`, "^", "`")
	want := []configSnippet{
		{3, "log:\n  level: debug\n"},
		{8, "admin: {}\n```\n"},
		{29, "server:\n  listen: \":9001\"\n"},
		{34, "policy:\n  default_action: allow\n```\n"},
	}
	got, misplaced := extractConfigSnippets(markdown)
	// The untitled YAML fence at line 19 is reported.
	if !reflect.DeepEqual(got, want) || !reflect.DeepEqual(misplaced, []int{19}) {
		t.Fatalf("got %#v, misplaced %v\nwant %#v, misplaced [19]", got, misplaced, want)
	}
}

func TestExtractConfigSnippetsNearMisses(t *testing.T) {
	// ^ stands for a backtick. Each near miss would escape validation; the
	// one inside an example fence is content, and the last block is a snippet.
	markdown := strings.ReplaceAll(`^^^yaml{2} [config.yaml]
log: {level: a}
^^^

^^^yaml:line-numbers [config.yaml]
log: {level: b}
^^^

^^^yaml [config.yaml]{1}
log: {level: c}
^^^

> ^^^yaml [config.yaml]
> log: {level: d}
> ^^^

Use a ^yaml [config.yaml]^ fence.

^^^^md
^^^yaml{2} [config.yaml]
log: {level: e}
^^^
^^^^

^^^yaml [config.yaml]
log: {level: f}
^^^

^^^yml
log: {level: g}
^^^

^^^yaml{1}
log: {level: h}
^^^

^^^yaml:line-numbers
log: {level: i}
^^^
`, "^", "`")
	snippets, misplaced := extractConfigSnippets(markdown)
	if want := []configSnippet{{25, "log: {level: f}\n"}}; !reflect.DeepEqual(snippets, want) {
		t.Fatalf("snippets %#v, want %#v", snippets, want)
	}
	if want := []int{1, 5, 9, 13, 17, 29, 33, 37}; !reflect.DeepEqual(misplaced, want) {
		t.Fatalf("misplaced lines %v, want %v", misplaced, want)
	}
}

func TestParseConfigSnippet(t *testing.T) {
	for _, tc := range []struct{ snippet, action, level string }{
		{"log:\n  level: debug\n", "deny", "debug"},
		{"policy:\n  default_action: allow\n", "allow", "info"},
		{"policy: {}\nlog: {level: warn}\n", "deny", "warn"},
		{"log:\n  level: ${LOG_LEVEL:-error}\n", "deny", "error"},
	} {
		c, _, err := parseConfigSnippet(tc.snippet)
		if err != nil {
			t.Fatalf("%q: %v", tc.snippet, err)
		}
		if c.Policy.DefaultAction != tc.action || c.Log.Level != tc.level {
			t.Fatalf("%q: default action %q, level %q", tc.snippet, c.Policy.DefaultAction, c.Log.Level)
		}
	}
	for _, snippet := range []string{"", "- a\n", "log: [\n", "log: {}\n---\nlog: {}\n", "log:\n  level: 1\n", "routes: {}\n", "log:\n  level: ${LOG_LEVEL}\n", "policy: deny\n"} {
		if _, _, err := parseConfigSnippet(snippet); err == nil {
			t.Fatalf("%q: invalid snippet accepted", snippet)
		}
	}
}
