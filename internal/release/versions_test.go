package release

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// README.md is read as it is on GitHub, so a version it names is written
// literally, between these markers. The release PR updates it: release-please's
// generic updater replaces, on each line between the markers, only the first
// SemVer string, and only in the files listed in extra-files. A README.md that
// names no version needs no markers.
//
// The pages in docs/ write the placeholder instead, which the documentation
// build replaces with the release it documents (docs/.vitepress/config.mts):
// a page can name the version more than once on a line, as in a download URL,
// and no release PR has to touch it.
//
// A skill for users, in skills/, is published as it is, at the site root,
// which describes the latest release: it names no version, and sends the
// agent to the documentation for the release.
//
// The files in docs/examples/, which pages include with <<<, are not
// replaced. A Kubernetes example names the image of tessera literally, so
// that the manifests of a release run that release, on a line that ends with
// the inline marker: release-please's generic updater replaces the first
// SemVer string of such a line, in the files listed in extra-files.
const (
	blockStart   = "<!-- x-release-please-start-version -->"
	blockEnd     = "<!-- x-release-please-end -->"
	inlineMarker = "# x-release-please-version"
	placeholder  = "{{VERSION}}"
)

var (
	repoRoot = filepath.Join("..", "..")

	// Like release-please's own pattern, without word boundaries: it also
	// finds the 1.27.3 in go1.27.3.
	semver = regexp.MustCompile(`\d+\.\d+\.\d+(?:-[0-9A-Za-z.]+)?`)

	// References to a released version: the image tag, a download URL and an
	// asset name.
	references = []*regexp.Regexp{
		regexp.MustCompile(`ghcr\.io/gtriggiano/tessera:(\d+\.\d+\.\d+(?:-[0-9A-Za-z.]+)?)`),
		regexp.MustCompile(`releases/download/v(\d+\.\d+\.\d+(?:-[0-9A-Za-z.]+)?)/`),
		regexp.MustCompile(`tessera_(\d+\.\d+\.\d+(?:-[0-9A-Za-z.]+)?)_`),
	}

	// Any tag of the image: a floating tag such as latest, or a minor version,
	// would not name the release a page documents.
	imageTag = regexp.MustCompile(`ghcr\.io/gtriggiano/tessera:(\{\{VERSION\}\}|[0-9A-Za-z._$\{\}-]+)`)

	// A run of numbers separated by dots: one of three numbers is a version,
	// one of four an IPv4 address.
	dottedNumbers = regexp.MustCompile(`[0-9]+(?:\.[0-9]+)+`)

	// A shell variable that stands for the version: readers get commands they
	// can paste as they are.
	versionVariable = regexp.MustCompile(`\bVERSION=|\$\{?VERSION\b`)
)

// checkReadmeReferences returns the problems of a file that names the version
// literally: a version reference outside a marked block, a version in a block
// different from the released one, a block line with more than one version,
// unbalanced markers, an image tag that is not a full version and a VERSION
// shell variable. marked reports whether the file has at least one block.
func checkReadmeReferences(name, content, version string) (problems []string, marked bool) {
	inBlock := false
	for i, line := range strings.Split(content, "\n") {
		at := fmt.Sprintf("%s:%d", name, i+1)
		switch strings.TrimSpace(line) {
		case blockStart:
			if inBlock {
				problems = append(problems, at+": block opened inside another block")
			}
			inBlock, marked = true, true
			continue
		case blockEnd:
			if !inBlock {
				problems = append(problems, at+": block closed without being opened")
			}
			inBlock = false
			continue
		}
		if strings.Contains(line, "x-release-please") {
			problems = append(problems, at+": use the block markers on lines of their own")
			continue
		}
		if versionVariable.MatchString(line) {
			problems = append(problems, at+": a VERSION shell variable: write the version itself, in a block")
		}
		for _, m := range imageTag.FindAllStringSubmatch(line, -1) {
			if tag := m[1]; !semver.MatchString(tag) {
				problems = append(problems, fmt.Sprintf("%s: image tag %q: write the version, in a block", at, tag))
			}
		}
		if inBlock {
			found := semver.FindAllString(line, -1)
			if len(found) > 1 {
				problems = append(problems, fmt.Sprintf("%s: %d versions on one line in a block (%s): release-please replaces only the first", at, len(found), strings.Join(found, ", ")))
			}
			for _, v := range found {
				if v != version {
					problems = append(problems, fmt.Sprintf("%s: version %s in a block, want %s (the version in .release-please-manifest.json)", at, v, version))
				}
			}
			continue
		}
		for _, re := range references {
			for _, m := range re.FindAllStringSubmatch(line, -1) {
				problems = append(problems, fmt.Sprintf("%s: %q is outside a block: release-please would not update it", at, m[0]))
			}
		}
	}
	if inBlock {
		problems = append(problems, name+": block not closed")
	}
	return problems, marked
}

// checkPageReferences returns the problems of a page in docs/: a literal
// version in an image tag, a download URL or an asset name, an image tag that
// is not the placeholder, a VERSION shell variable and a release-please
// marker, which nothing updates there.
func checkPageReferences(name, content string) (problems []string) {
	for i, line := range strings.Split(content, "\n") {
		at := fmt.Sprintf("%s:%d", name, i+1)
		if strings.Contains(line, "x-release-please") {
			problems = append(problems, at+": a release-please marker: no release PR updates the pages in docs/, write "+placeholder)
		}
		if versionVariable.MatchString(line) {
			problems = append(problems, at+": a VERSION shell variable: write "+placeholder)
		}
		for _, m := range imageTag.FindAllStringSubmatch(line, -1) {
			if tag := m[1]; tag != placeholder && !semver.MatchString(tag) {
				problems = append(problems, fmt.Sprintf("%s: image tag %q: write %s", at, tag, placeholder))
			}
		}
		for _, re := range references {
			for _, m := range re.FindAllStringSubmatch(line, -1) {
				problems = append(problems, fmt.Sprintf("%s: %q names a version: write %s", at, m[0], placeholder))
			}
		}
	}
	return problems
}

// checkSkillReferences returns the problems of a skill for users: the
// placeholder, which the build does not replace in a skill, a literal version
// in an image tag, a download URL or an asset name, any other image tag, a
// VERSION shell variable, a release-please marker, and any version of three
// numbers, of tessera or of another program, in the prose too.
func checkSkillReferences(name, content string) (problems []string) {
	for i, line := range strings.Split(content, "\n") {
		at := fmt.Sprintf("%s:%d", name, i+1)
		if strings.Contains(line, placeholder) {
			problems = append(problems, fmt.Sprintf("%s: %s in a skill: the build publishes the skill as it is, write ghcr.io/gtriggiano/tessera:<version>", at, placeholder))
		}
		if strings.Contains(line, "x-release-please") {
			problems = append(problems, at+": a release-please marker: a skill names no version")
		}
		if versionVariable.MatchString(line) {
			problems = append(problems, at+": a VERSION shell variable: a skill names no version")
		}
		for _, m := range imageTag.FindAllStringSubmatch(line, -1) {
			if m[1] != placeholder {
				problems = append(problems, fmt.Sprintf("%s: image tag %q: a skill names no version, write ghcr.io/gtriggiano/tessera:<version>", at, m[1]))
			}
		}
		for _, re := range references {
			for _, m := range re.FindAllStringSubmatch(line, -1) {
				problems = append(problems, fmt.Sprintf("%s: %q names a version: a skill describes the latest release", at, m[0]))
			}
		}
		for _, n := range dottedNumbers.FindAllString(line, -1) {
			if strings.Count(n, ".") == 2 {
				problems = append(problems, fmt.Sprintf("%s: %q is a version: a skill describes the latest release, and sends the agent to the documentation for versions", at, n))
			}
		}
	}
	return problems
}

// checkExampleReferences returns the problems of a file in docs/examples/: a
// version reference on a line without the inline marker, a marker elsewhere
// than at the end of the line of an image of tessera, a version on that line
// different from the released one or not alone, the placeholder, which the
// build does not replace in an included file, an image tag that is not a full
// version and a VERSION shell variable. marked reports whether the file has
// at least one marked line.
func checkExampleReferences(name, content, version string) (problems []string, marked bool) {
	for i, line := range strings.Split(content, "\n") {
		at := fmt.Sprintf("%s:%d", name, i+1)
		if strings.Contains(line, placeholder) {
			problems = append(problems, fmt.Sprintf("%s: %s in a file that pages include: the build does not replace it, write the version on a line that ends with %s", at, placeholder, inlineMarker))
		}
		if versionVariable.MatchString(line) {
			problems = append(problems, at+": a VERSION shell variable: write the version, on a line that ends with "+inlineMarker)
		}
		for _, m := range imageTag.FindAllStringSubmatch(line, -1) {
			if tag := m[1]; tag != placeholder && !semver.MatchString(tag) {
				problems = append(problems, fmt.Sprintf("%s: image tag %q: write the version, on a line that ends with %s", at, tag, inlineMarker))
			}
		}
		if strings.Contains(line, "x-release-please") {
			if !strings.HasSuffix(strings.TrimRight(line, " \t"), " "+inlineMarker) {
				problems = append(problems, fmt.Sprintf("%s: write the marker %s at the end of the line of the image", at, inlineMarker))
				continue
			}
			marked = true
			if !references[0].MatchString(line) {
				problems = append(problems, at+": the marker is not on the line of an image of tessera")
			}
			found := semver.FindAllString(line, -1)
			if len(found) > 1 {
				problems = append(problems, fmt.Sprintf("%s: %d versions on a marked line (%s): release-please replaces only the first", at, len(found), strings.Join(found, ", ")))
			}
			for _, v := range found {
				if v != version {
					problems = append(problems, fmt.Sprintf("%s: version %s on a marked line, want %s (the version in .release-please-manifest.json)", at, v, version))
				}
			}
			continue
		}
		for _, re := range references {
			for _, m := range re.FindAllStringSubmatch(line, -1) {
				problems = append(problems, fmt.Sprintf("%s: %q is on a line without %s: release-please would not update it", at, m[0], inlineMarker))
			}
		}
	}
	return problems, marked
}

func TestCheckExampleReferences(t *testing.T) {
	const version = "0.2.0"
	for _, tc := range []struct {
		name, content string
		wantProblem   string // empty: no problem
		wantMarked    bool
	}{
		{name: "no references", content: "policy:\n  default_action: deny\n"},
		{name: "marked image", content: "          image: ghcr.io/gtriggiano/tessera:0.2.0 # x-release-please-version\n", wantMarked: true},
		{name: "another image", content: "image: envoyproxy/envoy:v1.40.2@sha256:8de97e654644827d62afdbf7e1d3dc9fee01a8690d410dd1c63a30dc6b6cecbb\n"},
		{name: "image without the marker", content: "image: ghcr.io/gtriggiano/tessera:0.2.0\n", wantProblem: "on a line without"},
		{name: "version changed by hand", content: "image: ghcr.io/gtriggiano/tessera:0.1.9 # x-release-please-version\n", wantProblem: "version 0.1.9 on a marked line", wantMarked: true},
		{name: "two versions on a marked line", content: "image: ghcr.io/gtriggiano/tessera:0.2.0 # 0.2.0 x-release-please-version\n", wantProblem: "at the end of the line"},
		{name: "another version on a marked line", content: "image: ghcr.io/gtriggiano/tessera:0.2.0 # go 1.27.3 # x-release-please-version\n", wantProblem: "2 versions on a marked line", wantMarked: true},
		{name: "marker without an image", content: "version: 0.2.0 # x-release-please-version\n", wantProblem: "not on the line of an image", wantMarked: true},
		{name: "block marker", content: "# x-release-please-start-version\nimage: ghcr.io/gtriggiano/tessera:0.2.0\n# x-release-please-end\n", wantProblem: "at the end of the line"},
		{name: "placeholder", content: "image: ghcr.io/gtriggiano/tessera:{{VERSION}}\n", wantProblem: "does not replace it"},
		{name: "floating image tag", content: "image: ghcr.io/gtriggiano/tessera:latest\n", wantProblem: `image tag "latest"`},
		{name: "VERSION variable", content: "TAG=${VERSION}\n", wantProblem: "VERSION shell variable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			problems, marked := checkExampleReferences("tessera.yaml", tc.content, version)
			if marked != tc.wantMarked {
				t.Errorf("marked = %v, want %v", marked, tc.wantMarked)
			}
			checkProblems(t, problems, tc.wantProblem)
		})
	}
}

func TestCheckReadmeReferences(t *testing.T) {
	const version = "0.2.0"
	block := func(lines ...string) string {
		return blockStart + "\n" + strings.Join(lines, "\n") + "\n" + blockEnd + "\n"
	}
	for _, tc := range []struct {
		name, content string
		wantProblem   string // empty: no problem
		wantMarked    bool
	}{
		{name: "no references", content: "Install tessera.\n"},
		{name: "references in a block", content: block("docker pull ghcr.io/gtriggiano/tessera:0.2.0", "tar -xzf tessera_0.2.0_linux_amd64.tar.gz"), wantMarked: true},
		{name: "VERSION variable", content: block("VERSION=0.2.0") + "docker pull ghcr.io/gtriggiano/tessera:$VERSION\n", wantProblem: "VERSION shell variable", wantMarked: true},
		{name: "floating image tag", content: "docker pull ghcr.io/gtriggiano/tessera:latest\n", wantProblem: `image tag "latest"`},
		{name: "minor image tag", content: "image: ghcr.io/gtriggiano/tessera:0.2\n", wantProblem: `image tag "0.2"`},
		{name: "image name without a tag", content: "The image `ghcr.io/gtriggiano/tessera` is public, pinned as `ghcr.io/gtriggiano/tessera@sha256:…`.\n"},
		{name: "image reference outside a block", content: "docker pull ghcr.io/gtriggiano/tessera:0.2.0\n", wantProblem: "outside a block"},
		{name: "asset name outside a block", content: "tar -xzf tessera_0.2.0_linux_amd64.tar.gz\n", wantProblem: "outside a block"},
		{name: "version changed by hand", content: block("IMAGE=ghcr.io/gtriggiano/tessera:0.1.9"), wantProblem: "version 0.1.9 in a block", wantMarked: true},
		{name: "two versions on a line", content: block("curl -LO .../releases/download/v0.2.0/tessera_0.2.0_linux_amd64.tar.gz"), wantProblem: "2 versions on one line", wantMarked: true},
		{name: "another version in a block", content: block("docker pull ghcr.io/gtriggiano/tessera:0.2.0", "go install golang.org/dl/go1.27.3"), wantProblem: "version 1.27.3 in a block", wantMarked: true},
		{name: "unclosed block", content: blockStart + "\ndocker pull ghcr.io/gtriggiano/tessera:0.2.0\n", wantProblem: "block not closed", wantMarked: true},
		{name: "inline marker", content: "docker pull ghcr.io/gtriggiano/tessera:0.2.0 <!-- x-release-please-version -->\n", wantProblem: "lines of their own"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			problems, marked := checkReadmeReferences("README.md", tc.content, version)
			if marked != tc.wantMarked {
				t.Errorf("marked = %v, want %v", marked, tc.wantMarked)
			}
			checkProblems(t, problems, tc.wantProblem)
		})
	}
}

func TestCheckPageReferences(t *testing.T) {
	for _, tc := range []struct {
		name, content string
		wantProblem   string // empty: no problem
	}{
		{name: "no references", content: "Install tessera.\n"},
		{name: "placeholder before punctuation", content: "Use `ghcr.io/gtriggiano/tessera:{{VERSION}}`, or ghcr.io/gtriggiano/tessera:{{VERSION}}.\n"},
		{name: "placeholder", content: "docker pull ghcr.io/gtriggiano/tessera:{{VERSION}}\ncurl -LO .../releases/download/v{{VERSION}}/tessera_{{VERSION}}_linux_amd64.tar.gz\n"},
		{name: "image name without a tag", content: "The image `ghcr.io/gtriggiano/tessera` is public, pinned as `ghcr.io/gtriggiano/tessera@sha256:…`.\n"},
		{name: "another version", content: "You need Go 1.27.3 or later, and a port such as 127.0.0.1:9090.\n"},
		{name: "literal image tag", content: "docker pull ghcr.io/gtriggiano/tessera:0.2.0\n", wantProblem: "names a version"},
		{name: "literal download URL", content: "curl -LO .../releases/download/v0.2.0/checksums.txt\n", wantProblem: "names a version"},
		{name: "literal asset name", content: "tar -xzf tessera_0.2.0_linux_amd64.tar.gz\n", wantProblem: "names a version"},
		{name: "floating image tag", content: "docker pull ghcr.io/gtriggiano/tessera:latest\n", wantProblem: `image tag "latest"`},
		{name: "minor image tag", content: "image: ghcr.io/gtriggiano/tessera:0.2\n", wantProblem: `image tag "0.2"`},
		{name: "VERSION set", content: "VERSION=0.2.0\n", wantProblem: "VERSION shell variable"},
		{name: "VERSION used", content: "docker pull \"ghcr.io/gtriggiano/tessera:${VERSION}\"\n", wantProblem: "VERSION shell variable"},
		{name: "release-please marker", content: blockStart + "\n", wantProblem: "release-please marker"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkProblems(t, checkPageReferences("page.md", tc.content), tc.wantProblem)
		})
	}
}

func TestCheckSkillReferences(t *testing.T) {
	for _, tc := range []struct {
		name, content string
		wantProblem   string // empty: no problem
	}{
		{name: "no references", content: "Deploy tessera.\n"},
		{name: "version to fill in", content: "docker run --rm ghcr.io/gtriggiano/tessera:<version> config validate\n"},
		{name: "image name without a tag", content: "The container image `ghcr.io/gtriggiano/tessera`.\n"},
		{name: "addresses and two-part numbers", content: "Run `tessera eval --ip 192.0.2.10`, at 127.0.0.1:9001, on Kubernetes 1.29, with the X.Y tag.\n"},
		{name: "version in the prose", content: "This skill describes tessera 9.9.9.\n", wantProblem: `"9.9.9" is a version`},
		{name: "version of another program", content: "Run Envoy 1.40.2.\n", wantProblem: `"1.40.2" is a version`},
		{name: "placeholder", content: "docker pull ghcr.io/gtriggiano/tessera:{{VERSION}}\n", wantProblem: "the build publishes the skill as it is"},
		{name: "literal image tag", content: "docker pull ghcr.io/gtriggiano/tessera:0.2.0\n", wantProblem: "names a version"},
		{name: "literal asset name", content: "tar -xzf tessera_0.2.0_linux_amd64.tar.gz\n", wantProblem: "names a version"},
		{name: "floating image tag", content: "docker pull ghcr.io/gtriggiano/tessera:latest\n", wantProblem: `image tag "latest"`},
		{name: "VERSION variable", content: "docker pull ghcr.io/gtriggiano/tessera:$VERSION\n", wantProblem: "VERSION shell variable"},
		{name: "release-please marker", content: "image: ghcr.io/gtriggiano/tessera:0.2.0 # x-release-please-version\n", wantProblem: "release-please marker"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkProblems(t, checkSkillReferences("SKILL.md", tc.content), tc.wantProblem)
		})
	}
}

func checkProblems(t *testing.T, problems []string, want string) {
	t.Helper()
	if want == "" {
		if len(problems) > 0 {
			t.Errorf("unexpected problems: %q", problems)
		}
		return
	}
	if !slices.ContainsFunc(problems, func(p string) bool { return strings.Contains(p, want) }) {
		t.Errorf("problems %q, want one containing %q", problems, want)
	}
}

// TestRepositoryVersionReferences checks README.md, every page in docs/,
// every file in docs/examples/ and every skill in skills/.
func TestRepositoryVersionReferences(t *testing.T) {
	version := manifestVersion(t)
	extraFiles := configuredExtraFiles(t)

	const readme = "README.md"
	data, err := os.ReadFile(filepath.Join(repoRoot, readme))
	if err != nil {
		t.Fatal(err)
	}
	problems, marked := checkReadmeReferences(readme, string(data), version)
	for _, p := range problems {
		t.Error(p)
	}
	if marked && !slices.Contains(extraFiles, readme) {
		t.Errorf("%s has version blocks but is not in extra-files in release-please-config.json: the release PR would not update it", readme)
	}
	for _, name := range extraFiles {
		if strings.HasPrefix(name, "docs/") && !strings.HasPrefix(name, "docs/examples/") {
			t.Errorf("extra-files in release-please-config.json lists %s: the pages in docs/ write %s, which the documentation build replaces", name, placeholder)
		}
		if _, err := os.Stat(filepath.Join(repoRoot, name)); err != nil {
			t.Errorf("extra-files in release-please-config.json lists %s: %v", name, err)
		}
	}

	err = filepath.WalkDir(filepath.Join(repoRoot, "docs"), func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == "node_modules" || d.Name() == ".vitepress") {
			return filepath.SkipDir
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(repoRoot, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		// The build does not replace the placeholder in the files that pages
		// include with <<<.
		example := strings.HasPrefix(rel, "docs/examples/")
		if !example && !strings.HasSuffix(path, ".md") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if !example {
			for _, p := range checkPageReferences(rel, string(data)) {
				t.Error(p)
			}
			return nil
		}
		problems, marked := checkExampleReferences(rel, string(data), version)
		for _, p := range problems {
			t.Error(p)
		}
		listed := slices.Contains(extraFiles, rel)
		if marked && !listed {
			t.Errorf("%s names the version on a marked line but is not in extra-files in release-please-config.json: the release PR would not update it", rel)
		}
		if listed && !marked {
			t.Errorf("extra-files in release-please-config.json lists %s, which has no line that ends with %s", rel, inlineMarker)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	skills, err := filepath.Glob(filepath.Join(repoRoot, "skills", "*", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	if len(skills) == 0 {
		t.Error("no skills/*/SKILL.md: the documentation build publishes at least one skill for users")
	}
	for _, path := range skills {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		rel, err := filepath.Rel(repoRoot, path)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range checkSkillReferences(filepath.ToSlash(rel), string(data)) {
			t.Error(p)
		}
	}
}

func manifestVersion(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(repoRoot, ".release-please-manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var manifest map[string]string
	if err := json.Unmarshal(data, &manifest); err != nil {
		t.Fatal(err)
	}
	version := manifest["."]
	if !semver.MatchString(version) {
		t.Fatalf(".release-please-manifest.json: version of %q is %q, want a SemVer version", ".", version)
	}
	return version
}

func configuredExtraFiles(t *testing.T) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(repoRoot, "release-please-config.json"))
	if err != nil {
		t.Fatal(err)
	}
	var config struct {
		Packages map[string]struct {
			ExtraFiles []json.RawMessage `json:"extra-files"`
		} `json:"packages"`
	}
	if err := json.Unmarshal(data, &config); err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, raw := range config.Packages["."].ExtraFiles {
		// An entry is a path, or an object with a type and a path.
		var path string
		if err := json.Unmarshal(raw, &path); err != nil {
			var entry struct {
				Type string `json:"type"`
				Path string `json:"path"`
			}
			if err := json.Unmarshal(raw, &entry); err != nil {
				t.Fatalf("release-please-config.json: extra-files entry %s: %v", raw, err)
			}
			if entry.Type != "generic" {
				t.Errorf("release-please-config.json: extra-files entry %s: want type generic", raw)
			}
			path = entry.Path
		}
		paths = append(paths, path)
	}
	if len(paths) == 0 {
		t.Fatal("release-please-config.json: no extra-files for package .")
	}
	return paths
}
