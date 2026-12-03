package k8s

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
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

// geoipupdateContainers returns the containers and init containers of the
// Deployments of the manifest path that run the image of geoipupdate, by
// name.
func geoipupdateContainers(t *testing.T, path string) map[string]map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]map[string]any{}
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	for {
		var object struct {
			Kind string `yaml:"kind"`
			Spec struct {
				Template struct {
					Spec struct {
						InitContainers []map[string]any `yaml:"initContainers"`
						Containers     []map[string]any `yaml:"containers"`
					} `yaml:"spec"`
				} `yaml:"template"`
			} `yaml:"spec"`
		}
		if err := decoder.Decode(&object); errors.Is(err, io.EOF) {
			return found
		} else if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		if object.Kind != "Deployment" {
			continue
		}
		pod := object.Spec.Template.Spec
		for _, c := range slices.Concat(pod.InitContainers, pod.Containers) {
			if image, _ := c["image"].(string); strings.HasPrefix(image, "ghcr.io/maxmind/geoipupdate:") {
				found[c["name"].(string)] = c
			}
		}
	}
}

// TestGeoipupdateContainers fails when a geoipupdate container of one
// Kubernetes example differs from the one of the same name in the other in
// its image, command, arguments or environment: a setting that one of them
// loses, such as GEOIPUPDATE_DB_DIR, breaks its downloads.
func TestGeoipupdateContainers(t *testing.T) {
	dir := filepath.Join(repoRoot, "docs", "examples", "kubernetes")
	central := geoipupdateContainers(t, filepath.Join(dir, "central", "tessera.yaml"))
	sidecar := geoipupdateContainers(t, filepath.Join(dir, "sidecar", "proxy.yaml"))
	if len(central) == 0 {
		t.Fatal("central/tessera.yaml: no geoipupdate container")
	}
	for name, c := range central {
		s, ok := sidecar[name]
		if !ok {
			t.Errorf("sidecar/proxy.yaml: no geoipupdate container %s, which central/tessera.yaml has", name)
			continue
		}
		for _, field := range []string{"image", "command", "args", "env"} {
			if !reflect.DeepEqual(c[field], s[field]) {
				t.Errorf("container %s: %s differs between central/tessera.yaml and sidecar/proxy.yaml:\n%v\n%v", name, field, c[field], s[field])
			}
		}
	}
	for name := range sidecar {
		if _, ok := central[name]; !ok {
			t.Errorf("central/tessera.yaml: no geoipupdate container %s, which sidecar/proxy.yaml has", name)
		}
	}
}
