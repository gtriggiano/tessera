package agentdocs

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

var repoRoot = filepath.Join("..", "..")

const (
	sharedSkills = ".agents/skills"
	claudeSkills = ".claude/skills"
	// userSkills holds the skills for users of tessera, which the
	// documentation build publishes (docs/.vitepress/llms.ts).
	userSkills = "skills"
)

var (
	// skillNameRE is the name rule of the Agent Skills specification
	// (https://agentskills.io/specification), with its 64-character limit
	// checked apart.
	skillNameRE  = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	skillRowRE   = regexp.MustCompile("(?m)^\\| `([a-z0-9-]+)` \\|")
	linkRE       = regexp.MustCompile(`\[[^\]]*\]\(([^)\s]+)(?:\s+"[^"]*")?\)`)
	codeSpanRE   = regexp.MustCompile("`([^`\n]+)`")
	headingRE    = regexp.MustCompile(`^#{1,6}\s+(.*?)(?:\s+#+)?\s*$`)
	makeLineRE   = regexp.MustCompile(`^\s*make ([a-z][a-z-]*)`)
	makeTargetRE = regexp.MustCompile(`(?m)^([A-Za-z0-9_.-]+):`)
	testNameRE   = regexp.MustCompile(`\bTest[A-Z][A-Za-z0-9_]*`)
	testFuncRE   = regexp.MustCompile(`(?m)^func (Test[A-Za-z0-9_]*)\(`)
	// repoPathRE matches a path under a tracked top-level directory, and
	// goFileRE a Go file name without a directory, wherever they start a token
	// that is not a glob such as *_test.go.
	repoPathRE = regexp.MustCompile(`(?:^|[^A-Za-z0-9_./*-])((?:cmd|internal|docs|\.github|\.agents|\.claude)/[A-Za-z0-9_./-]*)`)
	goFileRE   = regexp.MustCompile(`(?:^|[^A-Za-z0-9_./*-])([A-Za-z0-9_]+\.go)\b`)
	// The public names that a user skill writes: a configuration key, alone or
	// followed by a value as in `policy.mode: audit`, a flag of the CLI, a
	// built-in metric and a log event as a line of the log writes it.
	configKeyRE = regexp.MustCompile(`^([a-z_]+(?:\.[a-z_<>\[\]0-9]+)*)(?:: .+)?$`)
	listIndexRE = regexp.MustCompile(`\[[0-9]*\]$`)
	// nameRE matches a file name or a host name, which a code span can write
	// like a configuration key: config.yaml, go.mod, admin.example.com.
	nameRE   = regexp.MustCompile(`\.(?:ya?ml|md|txt|json|geojson|mmdb|crt|key|pem|mod|sum|com|net|org|io|local)$`)
	flagRE   = regexp.MustCompile(`(?:^|[\s\[])(--[a-z][a-z-]*)`)
	wordRE   = regexp.MustCompile(`^[a-z]+$`)
	metricRE = regexp.MustCompile(`\btessera_[a-z0-9_]+`)
	eventRE  = regexp.MustCompile(`\bmsg=([a-z_]+)`)
)

// attributeRoots are the first parts of the attributes of the expression
// language, which a code span can name like a configuration key, such as
// client.ip. sets is a configuration key too, and is checked as one.
var attributeRoots = []string{"request", "client", "sets", "geo", "asn", "ua", "decision"}

// ignoredPaths are named in the instructions as build output that a clone does
// not have until a build creates it.
var ignoredPaths = []string{"docs/node_modules/", "docs/.vitepress/dist/", "docs/reference/bot-names.md"}

type skill struct {
	Name        string `yaml:"name"`
	Description string `yaml:"description"`
}

// goSources lists the Go files of the module: the base names of all of them,
// and the test functions they declare.
type goSources struct {
	files map[string]bool
	tests map[string]bool
}

func TestClaudeMDImportsAgentsMD(t *testing.T) {
	for line := range strings.Lines(read(t, "CLAUDE.md")) {
		if strings.TrimSpace(line) == "@AGENTS.md" {
			return
		}
	}
	t.Error("CLAUDE.md: no line @AGENTS.md; Claude Code would not load the shared instructions")
}

func TestSkills(t *testing.T) {
	names := skillDirs(t, sharedSkills)
	if len(names) == 0 {
		t.Fatalf("%s: no skills", sharedSkills)
	}
	_, index, _ := strings.Cut(read(t, "AGENTS.md"), "\n## Skills\n")
	var listed []string
	for _, m := range skillRowRE.FindAllStringSubmatch(index, -1) {
		listed = append(listed, m[1])
	}
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			sharedPath := path.Join(sharedSkills, name, "SKILL.md")
			shared := readSkill(t, sharedPath)
			if len(name) > 64 || !skillNameRE.MatchString(name) {
				t.Errorf("%s: the directory name is not a valid skill name", sharedPath)
			}
			if shared.Name != name {
				t.Errorf("%s: name %q differs from its directory", sharedPath, shared.Name)
			}
			if n := utf8.RuneCountInString(shared.Description); n == 0 || n > 1024 {
				t.Errorf("%s: description has %d characters, want 1 to 1024", sharedPath, n)
			}
			link := path.Join(claudeSkills, name)
			want := "../../" + path.Join(sharedSkills, name)
			if target, err := linkTarget(link); err != nil {
				t.Errorf("%s: %v; create it with: ln -s %s %s", link, err, want, link)
			} else if target != want {
				t.Errorf("%s: links to %s, want %s", link, target, want)
			}
			if !slices.Contains(listed, name) {
				t.Errorf("AGENTS.md: no row for %s in the Skills table", name)
			}
		})
	}
	for _, name := range listed {
		if !slices.Contains(names, name) {
			t.Errorf("AGENTS.md: the Skills table lists %s, which is not in %s", name, sharedSkills)
		}
	}
	for _, e := range dirEntries(t, claudeSkills) {
		if !e.IsDir() && !slices.Contains(names, e.Name()) {
			t.Errorf("%s: links to a skill that is not in %s", path.Join(claudeSkills, e.Name()), sharedSkills)
		}
	}
}

// TestUserSkills checks the skills that the documentation site publishes for
// users of tessera: the rules of the Agent Skills specification, and those of
// the build that publishes them. A user skill is read away from the
// repository, so it links to the published documentation only. The public
// names that it writes must exist, in the forms that unknown reads: the
// configuration keys, the commands and flags, the built-in metrics and the
// log events that the reference pages document.
func TestUserSkills(t *testing.T) {
	names := skillDirs(t, userSkills)
	if len(names) == 0 {
		t.Fatalf("%s: no skills", userSkills)
	}
	contributor := skillDirs(t, sharedSkills)
	ref := readPublicNames(t)
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			file := path.Join(userSkills, name, "SKILL.md")
			s := readSkill(t, file)
			if len(name) > 64 || !skillNameRE.MatchString(name) {
				t.Errorf("%s: the directory name is not a valid skill name", file)
			}
			if s.Name != name {
				t.Errorf("%s: name %q differs from its directory", file, s.Name)
			}
			if n := utf8.RuneCountInString(s.Description); n == 0 || n > 1024 {
				t.Errorf("%s: description has %d characters, want 1 to 1024", file, n)
			}
			if slices.Contains(contributor, name) {
				t.Errorf("%s: a skill of %s has the same name", file, sharedSkills)
			}
			text := read(t, file)
			if !strings.Contains(text, "\ndescription: "+s.Description+"\n") {
				t.Errorf("%s: write the description on one line, unquoted: the documentation build copies it into the index of the skills", file)
			}
			if n := strings.Count(text, "\n"); n > 500 {
				t.Errorf("%s: %d lines, want at most 500", file, n)
			}
			for _, e := range dirEntries(t, path.Join(userSkills, name)) {
				// The build leaves out hidden files, such as .DS_Store.
				if e.Name() != "SKILL.md" && !strings.HasPrefix(e.Name(), ".") {
					t.Errorf("%s: %s: the documentation build publishes a single SKILL.md per skill", file, e.Name())
				}
			}
			for _, m := range linkRE.FindAllStringSubmatch(codeSpanRE.ReplaceAllString(text, ""), -1) {
				if !strings.HasPrefix(m[1], "https://") {
					t.Errorf("%s: link to %s: a user skill is installed away from the repository, link to the published documentation", file, m[1])
				}
			}
			for _, m := range repoPathRE.FindAllStringSubmatch(text, -1) {
				t.Errorf("%s: names the repository path %s: a user skill is installed away from the repository", file, m[1])
			}
			for _, problem := range ref.unknown(text) {
				t.Errorf("%s: %s", file, problem)
			}
		})
	}
}

// publicNames holds the public names that the reference pages document.
type publicNames struct {
	// keys are the documented configuration keys, by part: sets, <name>, file.
	// freeMaps are the keys whose own keys the user names, such as the headers
	// of upstream.headers: a mapping of strings or of expressions.
	// attributes are the attributes that the expression language reference
	// writes in code spans, by part: client, ip.
	keys, freeMaps, attributes       [][]string
	commands, flags, metrics, events map[string]bool
}

// readPublicNames reads the names in the headings of the configuration, CLI,
// metrics and log references, the types of the configuration keys, the flags
// of the synopsis of the CLI, and the attributes in the code spans of the
// expression language reference.
func readPublicNames(t *testing.T) publicNames {
	t.Helper()
	cli := read(t, "docs/reference/cli.md")
	_, synopsis, _ := strings.Cut(cli, "\n## Synopsis\n")
	synopsis, _, _ = strings.Cut(synopsis, "\n## ")
	ref := publicNames{
		commands: headingCode(cli),
		flags:    map[string]bool{},
		metrics:  headingCode(read(t, "docs/reference/metrics.md")),
		events:   headingCode(read(t, "docs/reference/logs.md")),
	}
	for _, m := range flagRE.FindAllStringSubmatch(synopsis, -1) {
		ref.flags[m[1]] = true
	}
	for _, m := range codeSpanRE.FindAllStringSubmatch(read(t, "docs/reference/expressions.md"), -1) {
		if a := configKeyRE.FindStringSubmatch(m[1]); a != nil && strings.Contains(a[1], ".") {
			if parts := keyParts(a[1]); parts[0] != "sets" && slices.Contains(attributeRoots, parts[0]) {
				ref.attributes = append(ref.attributes, parts)
			}
		}
	}
	var key []string
	prose, _ := splitFences(read(t, "docs/reference/configuration.md"))
	for _, line := range prose {
		if m := headingRE.FindStringSubmatch(line); m != nil {
			key = nil
			if span := codeSpanRE.FindStringSubmatch(m[1]); span != nil && span[0] == m[1] {
				key = keyParts(span[1])
				ref.keys = append(ref.keys, key)
			}
		}
		if key != nil && (strings.HasPrefix(line, "**Type:** mapping of strings") || strings.HasPrefix(line, "**Type:** mapping of expressions")) {
			ref.freeMaps = append(ref.freeMaps, key)
		}
	}
	return ref
}

// keyParts splits a configuration key at its dots, with an item of a list
// written [], as in policy.rules[].name.
func keyParts(key string) []string {
	parts := strings.Split(key, ".")
	for i, p := range parts {
		parts[i] = listIndexRE.ReplaceAllString(p, "[]")
	}
	return parts
}

// documented reports whether a configuration key is documented: it is a key
// of the reference, or the beginning of one, such as sets.office for
// sets.<name>.file, or a key of a mapping whose own keys the user names. A
// part <name> of the reference stands for any name.
func (ref publicNames) documented(parts []string) bool {
	if begins(ref.keys, parts) {
		return true
	}
	for _, f := range ref.freeMaps {
		if len(parts) > len(f) && partsMatch(f, parts[:len(f)]) {
			return true
		}
	}
	return false
}

// begins reports whether parts is one of names, or the beginning of one, such
// as geo.country for geo.country.code.
func begins(names [][]string, parts []string) bool {
	for _, n := range names {
		if len(parts) <= len(n) && partsMatch(n[:len(parts)], parts) {
			return true
		}
	}
	return false
}

// partsMatch reports whether got has the parts of doc, where a part <name> of
// doc stands for any name.
func partsMatch(doc, got []string) bool {
	for i := range doc {
		if doc[i] != "<name>" && doc[i] != got[i] {
			return false
		}
	}
	return true
}

// nearTopLevel reports whether name is a documented top-level key, or one
// edit away from one: a letter added, removed or changed, as in client_ips.
func (ref publicNames) nearTopLevel(name string) bool {
	for _, k := range ref.keys {
		if len(k) == 1 && editDistance(k[0], name) <= 1 {
			return true
		}
	}
	return false
}

// editDistance is the Levenshtein distance between two strings of bytes.
func editDistance(a, b string) int {
	row := make([]int, len(b)+1)
	for j := range row {
		row[j] = j
	}
	for i := 1; i <= len(a); i++ {
		diagonal := row[0]
		row[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			diagonal, row[j] = row[j], min(row[j]+1, row[j-1]+1, diagonal+cost)
		}
	}
	return row[len(b)]
}

// unknown returns a problem for each public name in text that the references
// do not document:
//   - a dotted configuration key in a code span, alone or followed by a value
//     as in `policy.mode: audit`, whose first part is a top-level key or one
//     edit away from one, unless it is a file or a host name;
//   - an attribute in a code span, such as `client.ip`, that the expression
//     language reference does not write;
//   - every key of a yaml [config.yaml] block, and a YAML block without a
//     title;
//   - a command or a flag in a code span or in a line of a code block that
//     starts with tessera, and a flag in a code span that starts with it;
//   - a built-in metric, wherever it is: a custom metric,
//     tessera_x_<name>_total, is named by the configuration;
//   - a log event written as the log writes it, msg=<event>.
func (ref publicNames) unknown(text string) []string {
	var problems []string
	_, code := splitFences(text)
	var spans []string
	for _, m := range codeSpanRE.FindAllStringSubmatch(text, -1) {
		spans = append(spans, m[1])
	}
	for _, span := range spans {
		m := configKeyRE.FindStringSubmatch(strings.TrimSpace(span))
		if m == nil || !strings.Contains(m[1], ".") || nameRE.MatchString(m[1]) {
			continue
		}
		parts := keyParts(m[1])
		switch {
		case ref.documented(parts[:1]):
			if !ref.documented(parts) {
				problems = append(problems, fmt.Sprintf("names the configuration key %s, which the configuration reference does not document", m[1]))
			}
		case slices.Contains(attributeRoots, parts[0]):
			if !begins(ref.attributes, parts) {
				problems = append(problems, fmt.Sprintf("names the attribute %s, which the expression language reference does not document", m[1]))
			}
		case ref.nearTopLevel(parts[0]):
			problems = append(problems, fmt.Sprintf("names the configuration key %s, which the configuration reference does not document", m[1]))
		}
	}
	blocks, untitled := configBlocks(text)
	for range untitled {
		problems = append(problems, "has a YAML code block without a title: write yaml [config.yaml] for a tessera configuration, so that its keys are checked, or another title such as yaml [envoy.yaml]")
	}
	for _, block := range blocks {
		var doc yaml.Node
		if err := yaml.Unmarshal([]byte(block), &doc); err != nil {
			problems = append(problems, fmt.Sprintf("a yaml [config.yaml] block is not valid YAML: %v", err))
			continue
		}
		for _, parts := range yamlKeys(&doc, nil) {
			if !ref.documented(parts) {
				problems = append(problems, fmt.Sprintf("names the configuration key %s in a yaml [config.yaml] block, which the configuration reference does not document", strings.Join(parts, ".")))
			}
		}
	}
	for _, span := range append(spans, code...) {
		span = strings.TrimSpace(span)
		if span == "tessera" || strings.HasPrefix(span, "tessera ") {
			words := strings.Fields(span)
			command := words[0]
			for _, w := range words[1:] {
				if !wordRE.MatchString(w) {
					break
				}
				command += " " + w
			}
			if !ref.commands[command] {
				problems = append(problems, fmt.Sprintf("names the command %s, which the CLI reference does not document", command))
			}
		}
		if span == "tessera" || strings.HasPrefix(span, "tessera ") || strings.HasPrefix(span, "--") {
			for _, m := range flagRE.FindAllStringSubmatch(span, -1) {
				if !ref.flags[m[1]] {
					problems = append(problems, fmt.Sprintf("names the flag %s, which the synopsis of the CLI reference does not have", m[1]))
				}
			}
		}
	}
	for _, metric := range metricRE.FindAllString(text, -1) {
		if !strings.HasPrefix(metric, "tessera_x_") && !ref.metrics[metric] {
			problems = append(problems, fmt.Sprintf("names the metric %s, which the metrics reference does not document", metric))
		}
	}
	for _, m := range eventRE.FindAllStringSubmatch(text, -1) {
		if !ref.events[m[1]] {
			problems = append(problems, fmt.Sprintf("names the log event %s, which the log reference does not document", m[1]))
		}
	}
	return problems
}

// configBlocks returns the content of the code blocks whose info string is
// yaml [config.yaml], the blocks of a tessera configuration in the docs, and
// the number of YAML code blocks without a title, whose keys nothing checks.
func configBlocks(text string) (blocks []string, untitled int) {
	var block strings.Builder
	in, config := false, false
	for line := range strings.Lines(text) {
		trimmed := strings.TrimSpace(line)
		switch {
		case !in && strings.HasPrefix(trimmed, "```"):
			info := strings.TrimSpace(strings.TrimLeft(trimmed, "`"))
			in, config = true, info == "yaml [config.yaml]"
			if info == "yaml" || info == "yml" {
				untitled++
			}
			block.Reset()
		case in && trimmed == "```":
			in = false
			if config {
				blocks = append(blocks, block.String())
			}
		case in:
			block.WriteString(line)
		}
	}
	return blocks, untitled
}

// yamlKeys returns the keys of a YAML document by part, an item of a list
// written [] after the key of the list, as in policy.rules[].name.
func yamlKeys(node *yaml.Node, parts []string) [][]string {
	var keys [][]string
	switch node.Kind {
	case yaml.DocumentNode:
		for _, n := range node.Content {
			keys = append(keys, yamlKeys(n, parts)...)
		}
	case yaml.MappingNode:
		for i := 0; i+1 < len(node.Content); i += 2 {
			key := append(slices.Clone(parts), node.Content[i].Value)
			keys = append(keys, key)
			keys = append(keys, yamlKeys(node.Content[i+1], key)...)
		}
	case yaml.SequenceNode:
		if len(parts) == 0 {
			break
		}
		item := slices.Clone(parts)
		item[len(item)-1] += "[]"
		for _, n := range node.Content {
			keys = append(keys, yamlKeys(n, item)...)
		}
	}
	return keys
}

// headingCode returns the code spans of the ATX headings outside code fences,
// such as server.listen in "### `server.listen`".
func headingCode(text string) map[string]bool {
	names := map[string]bool{}
	prose, _ := splitFences(text)
	for _, line := range prose {
		if m := headingRE.FindStringSubmatch(line); m != nil {
			for _, span := range codeSpanRE.FindAllStringSubmatch(m[1], -1) {
				names[span[1]] = true
			}
		}
	}
	return names
}

// linkTarget returns the target of the symbolic link at file. A clone without
// symbolic links, such as one on Windows without core.symlinks, has a plain
// file that holds the target instead: linkTarget reads it, so that the content
// of the repository is checked on every platform.
func linkTarget(file string) (string, error) {
	p := filepath.Join(repoRoot, filepath.FromSlash(file))
	info, err := os.Lstat(p)
	switch {
	case err != nil:
		return "", err
	case info.Mode()&fs.ModeSymlink != 0:
		target, err := os.Readlink(p)
		return filepath.ToSlash(target), err
	case info.Mode().IsRegular():
		data, err := os.ReadFile(p)
		return string(data), err
	default:
		return "", errors.New("not a symbolic link")
	}
}

// TestReferences fails when an instruction file names something that does not
// exist: a relative link or its anchor, a path under a tracked top-level
// directory, a Go file, a Make target, or a Go test.
func TestReferences(t *testing.T) {
	// The links in .claude/skills lead to the shared skills; a directory there
	// is a skill for Claude Code only.
	files := []string{"AGENTS.md", "CLAUDE.md"}
	for _, dir := range []string{sharedSkills, claudeSkills} {
		for _, name := range skillDirs(t, dir) {
			files = append(files, path.Join(dir, name, "SKILL.md"))
		}
	}
	targets := map[string]bool{}
	for _, m := range makeTargetRE.FindAllStringSubmatch(read(t, "Makefile"), -1) {
		targets[m[1]] = true
	}
	src := readGoSources(t)
	for _, file := range files {
		text := read(t, file)
		// A link inside a code span is an example of Markdown, not a link.
		for _, m := range linkRE.FindAllStringSubmatch(codeSpanRE.ReplaceAllString(text, ""), -1) {
			checkLink(t, file, m[1])
		}
		for _, m := range repoPathRE.FindAllStringSubmatch(text, -1) {
			p := strings.TrimRight(m[1], ".,")
			if ignored(p) {
				continue
			}
			if _, err := os.Stat(filepath.Join(repoRoot, filepath.FromSlash(p))); err != nil {
				t.Errorf("%s: names %s, which does not exist", file, p)
			}
		}
		for _, m := range goFileRE.FindAllStringSubmatch(text, -1) {
			if !src.files[m[1]] {
				t.Errorf("%s: names %s, which is not a Go file of the module", file, m[1])
			}
		}
		for _, target := range makeTargets(text) {
			if !targets[target] {
				t.Errorf("%s: names make %s, which is not a Makefile target", file, target)
			}
		}
		for _, name := range testNameRE.FindAllString(text, -1) {
			if !src.tests[name] {
				t.Errorf("%s: names %s, which is not a test function", file, name)
			}
		}
	}
}

func TestSlug(t *testing.T) {
	for heading, want := range map[string]string{
		"Commit messages and pull request titles": "commit-messages-and-pull-request-titles",
		"AI coding agents":                        "ai-coding-agents",
		"`TESSERA_CONFIG`":                        "tessera_config",
		"CI, workflows and release tooling":       "ci-workflows-and-release-tooling",
	} {
		if got := slug(heading); got != want {
			t.Errorf("slug(%q) = %q, want %q", heading, got, want)
		}
	}
}

func TestMarkdownScanning(t *testing.T) {
	text := "# Title ##\nmake sure of it, `make check`\n```sh\n# not a heading\n  make docs-build FOO=1\n```\n## Next\n"
	if got, want := headings(text), []string{"title", "next"}; !slices.Equal(got, want) {
		t.Errorf("headings = %q, want %q", got, want)
	}
	if got, want := makeTargets(text), []string{"check", "docs-build"}; !slices.Equal(got, want) {
		t.Errorf("makeTargets = %q, want %q", got, want)
	}
	var files []string
	for _, m := range goFileRE.FindAllStringSubmatch("`cli.go`, a `*_test.go` file, internal/cli/cli_test.go and go.mod", -1) {
		files = append(files, m[1])
	}
	if want := []string{"cli.go"}; !slices.Equal(files, want) {
		t.Errorf("Go files = %q, want %q", files, want)
	}
}

func TestUserSkillNames(t *testing.T) {
	set := func(names ...string) map[string]bool {
		m := map[string]bool{}
		for _, n := range names {
			m[n] = true
		}
		return m
	}
	var keys [][]string
	for _, k := range []string{"server", "server.listen", "client_ip", "client_ip.from", "log", "log.decisions", "admin", "admin.listen", "policy", "policy.mode", "policy.rules", "policy.rules[].name", "sets", "sets.<name>.file", "upstream", "upstream.headers"} {
		keys = append(keys, keyParts(k))
	}
	ref := publicNames{
		keys:       keys,
		freeMaps:   [][]string{keyParts("upstream.headers")},
		attributes: [][]string{keyParts("client.ip"), keyParts("geo.country.code")},
		commands:   set("tessera eval", "tessera config validate"),
		flags:      set("--config", "--ip"),
		metrics:    set("tessera_decisions_total"),
		events:     set("decision"),
	}
	block := func(lines ...string) string {
		return "```yaml [config.yaml]\n" + strings.Join(lines, "\n") + "\n```\n"
	}
	for _, tc := range []struct {
		name, text, want string // want empty: no problem
	}{
		{name: "known names", text: "`server.listen`, `policy.mode: audit`, `sets.<name>.file`, `sets.office`, `sets.office.file`, `policy.rules[0].name`, `upstream.headers.x_country`, `sets.<name>.contains(...)`, `client.ip`, `geo.country.code`, `config.yaml`, `mode: audit`, `x_forwarded_for`, `tessera eval --ip 192.0.2.10`, `--config`, `tessera_decisions_total{enforced=\"false\"}`, `tessera_x_<name>_total`, `tessera: warning: ...`, `msg=decision`\n```sh\ntessera config validate --config config.yaml\ndocker run --rm image config validate\n```\n"},
		{name: "known keys in a block", text: block("client_ip:", "  from: x_forwarded_for", "sets:", "  office:", "    file: office.txt", "policy:", "  rules:", "    - name: admin", "upstream:", "  headers:", "    x-client-country: geo.country.code")},
		{name: "other YAML block", text: "```yaml [envoy.yaml]\nstatic_resources: {}\n```\n"},
		{name: "host and file names", text: "`www.example.com`, `admin.example.com`, `tessera.tessera.svc.cluster.local`, `envoy.filters.http.ext_authz`, `go.mod`, `geo.country`"},
		{name: "YAML block without a title", text: "```yaml\nserver: {}\n```\n", want: "YAML code block without a title"},
		{name: "unknown attribute", text: "`client.ipp`", want: "attribute client.ipp,"},
		{name: "top-level key one edit away", text: "`logs.decisions`", want: "configuration key logs.decisions,"},
		{name: "unknown key", text: "`policy.modes`", want: "configuration key policy.modes,"},
		{name: "unknown key with a value", text: "`policy.modes: audit`", want: "configuration key policy.modes,"},
		{name: "unknown top-level key", text: "`client_ips.from`", want: "configuration key client_ips.from,"},
		{name: "unknown key of a set", text: "`sets.office.fil`", want: "configuration key sets.office.fil,"},
		{name: "unknown key of a list item", text: "`policy.rules[].nam`", want: "configuration key policy.rules[].nam,"},
		{name: "unknown key in a block", text: block("client_ip:", "  frm: peer"), want: "configuration key client_ip.frm in a yaml [config.yaml] block"},
		{name: "unknown top-level key in a block", text: block("client_ips:", "  from: peer"), want: "configuration key client_ips in a yaml [config.yaml] block"},
		{name: "unknown key of a list item in a block", text: block("policy:", "  rules:", "    - nam: admin"), want: "configuration key policy.rules[].nam in a yaml [config.yaml] block"},
		{name: "invalid block", text: block("policy: [", "  - x"), want: "not valid YAML"},
		{name: "unknown command", text: "`tessera check`", want: "command tessera check"},
		{name: "unknown command in a fence", text: "```sh\ntessera config check --config config.yaml\n```\n", want: "command tessera config check"},
		{name: "unknown flag", text: "`tessera eval --address 192.0.2.10`", want: "flag --address"},
		{name: "unknown flag alone", text: "`--address`", want: "flag --address"},
		{name: "unknown metric", text: "tessera_decision_total", want: "metric tessera_decision_total"},
		{name: "unknown event", text: "msg=decisions", want: "log event decisions"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			problems := ref.unknown(tc.text)
			if tc.want == "" {
				if len(problems) > 0 {
					t.Errorf("unexpected problems: %q", problems)
				}
				return
			}
			if !slices.ContainsFunc(problems, func(p string) bool { return strings.Contains(p, tc.want) }) {
				t.Errorf("problems %q, want one containing %q", problems, tc.want)
			}
		})
	}
	// The references hold the names in the form that readPublicNames reads,
	// and document the roots of the attributes.
	documented := readPublicNames(t)
	for _, key := range []string{"server", "sets.<name>.file", "policy.rules[].name"} {
		if !slices.ContainsFunc(documented.keys, func(k []string) bool { return slices.Equal(k, keyParts(key)) }) {
			t.Errorf("readPublicNames: no key %s in the configuration reference", key)
		}
	}
	for _, attribute := range []string{"client.ip", "request.path", "geo.country.code", "ua.bot.name", "decision.action"} {
		if !begins(documented.attributes, keyParts(attribute)) {
			t.Errorf("readPublicNames: no attribute %s in the expression language reference", attribute)
		}
	}
	if !slices.ContainsFunc(documented.freeMaps, func(k []string) bool { return slices.Equal(k, keyParts("upstream.headers")) }) {
		t.Errorf("readPublicNames: upstream.headers is not a mapping of expressions in the configuration reference")
	}
	for _, want := range []struct {
		names map[string]bool
		name  string
	}{
		{documented.commands, "tessera config validate"}, {documented.flags, "--set"},
		{documented.metrics, "tessera_decisions_total"}, {documented.events, "decision"},
	} {
		if !want.names[want.name] {
			t.Errorf("readPublicNames: no %s in the references", want.name)
		}
	}
	expressions := read(t, "docs/reference/expressions.md")
	for _, root := range attributeRoots {
		if !strings.Contains(expressions, "`"+root+".") {
			t.Errorf("attributeRoots: %s is not an attribute of the expression language reference", root)
		}
	}
}

func checkLink(t *testing.T, file, link string) {
	t.Helper()
	if strings.Contains(link, "://") || strings.HasPrefix(link, "mailto:") {
		return
	}
	target, anchor, _ := strings.Cut(link, "#")
	if target == "" {
		target = file
	} else {
		target = path.Join(path.Dir(file), target)
	}
	data, err := os.ReadFile(filepath.Join(repoRoot, filepath.FromSlash(target)))
	if err != nil {
		t.Errorf("%s: link %s: %v", file, link, err)
		return
	}
	if anchor != "" && !slices.Contains(headings(string(data)), anchor) {
		t.Errorf("%s: link %s: no heading in %s has the anchor #%s", file, link, target, anchor)
	}
}

// headings returns the anchors of the ATX headings outside code fences.
func headings(text string) []string {
	var anchors []string
	prose, _ := splitFences(text)
	for _, line := range prose {
		if m := headingRE.FindStringSubmatch(line); m != nil {
			anchors = append(anchors, slug(m[1]))
		}
	}
	return anchors
}

// makeTargets returns the targets of the make commands in code spans, and in
// command lines inside code fences.
func makeTargets(text string) []string {
	var targets []string
	for _, m := range codeSpanRE.FindAllStringSubmatch(text, -1) {
		if args, ok := strings.CutPrefix(m[1], "make "); ok {
			if f := strings.Fields(args); len(f) > 0 {
				targets = append(targets, f[0])
			}
		}
	}
	_, code := splitFences(text)
	for _, line := range code {
		if m := makeLineRE.FindStringSubmatch(line); m != nil {
			targets = append(targets, m[1])
		}
	}
	return targets
}

// splitFences separates the lines outside code fences from the lines inside
// them; the fence lines belong to neither.
func splitFences(text string) (prose, code []string) {
	inFence := false
	for line := range strings.Lines(text) {
		line = strings.TrimSuffix(line, "\n")
		if trimmed := strings.TrimSpace(line); strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			inFence = !inFence
			continue
		}
		if inFence {
			code = append(code, line)
		} else {
			prose = append(prose, line)
		}
	}
	return prose, code
}

// slug is the anchor GitHub gives a heading, without the suffix it adds to
// repeated headings.
func slug(heading string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(heading)) {
		switch {
		case r == ' ':
			b.WriteByte('-')
		case r == '-' || r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
		}
	}
	return b.String()
}

func ignored(p string) bool {
	for _, prefix := range ignoredPaths {
		if strings.HasPrefix(p, prefix) {
			return true
		}
	}
	return false
}

func readGoSources(t *testing.T) goSources {
	t.Helper()
	src := goSources{files: map[string]bool{}, tests: map[string]bool{}}
	for _, dir := range []string{"cmd", "internal"} {
		err := filepath.WalkDir(filepath.Join(repoRoot, dir), func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") {
				return err
			}
			src.files[d.Name()] = true
			if !strings.HasSuffix(p, "_test.go") {
				return nil
			}
			data, err := os.ReadFile(p)
			for _, m := range testFuncRE.FindAllStringSubmatch(string(data), -1) {
				src.tests[m[1]] = true
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return src
}

// skillDirs returns the names of the directories in dir, without following
// symbolic links.
func skillDirs(t *testing.T, dir string) []string {
	t.Helper()
	var names []string
	for _, e := range dirEntries(t, dir) {
		if e.IsDir() {
			names = append(names, e.Name())
		}
	}
	return names
}

func dirEntries(t *testing.T, dir string) []fs.DirEntry {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(repoRoot, filepath.FromSlash(dir)))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	return entries
}

func readSkill(t *testing.T, file string) skill {
	t.Helper()
	text := read(t, file)
	rest, ok := strings.CutPrefix(text, "---\n")
	front, _, closed := strings.Cut(rest, "\n---\n")
	if !ok || !closed {
		t.Fatalf("%s: does not start with YAML frontmatter between --- lines", file)
	}
	var s skill
	if err := yaml.Unmarshal([]byte(front), &s); err != nil {
		t.Fatalf("%s: frontmatter: %v", file, err)
	}
	return s
}

func read(t *testing.T, file string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(repoRoot, filepath.FromSlash(file)))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
