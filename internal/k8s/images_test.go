package k8s

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var repoRoot = filepath.Join("..", "..")

// TestEnvoyImage fails when an Envoy image of the Kubernetes examples, or of
// their test, differs from the image of the end-to-end test, which
// Dependabot updates: change them together.
func TestEnvoyImage(t *testing.T) {
	dockerfile, err := os.ReadFile(filepath.Join(repoRoot, "internal", "e2e", "testdata", "Dockerfile"))
	if err != nil {
		t.Fatal(err)
	}
	from := regexp.MustCompile(`(?m)^FROM (envoyproxy/envoy:\S+@sha256:[0-9a-f]{64})$`).FindSubmatch(dockerfile)
	if from == nil {
		t.Fatal("internal/e2e/testdata/Dockerfile: no FROM of envoyproxy/envoy pinned by digest")
	}
	want := string(from[1])
	image := regexp.MustCompile(`envoyproxy/envoy[^\s"',\]]*`)
	found := 0
	for _, dir := range []string{filepath.Join(repoRoot, "docs", "examples", "kubernetes"), filepath.Join(repoRoot, "internal", "k8s", "testdata")} {
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || filepath.Ext(path) != ".yaml" {
				return err
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			name, _ := filepath.Rel(repoRoot, path)
			for i, line := range strings.Split(string(data), "\n") {
				for _, got := range image.FindAllString(line, -1) {
					found++
					if got != want {
						t.Errorf("%s:%d: %s, want %s, the image of internal/e2e/testdata/Dockerfile", filepath.ToSlash(name), i+1, got, want)
					}
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if found == 0 {
		t.Fatal("no Envoy image in the Kubernetes examples and their test")
	}
}
