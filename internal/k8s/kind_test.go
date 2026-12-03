//go:build k8s

package k8s

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gtriggiano/tessera/internal/mmdbtest"
)

// run runs a command and returns its standard output, trimmed.
func run(ctx context.Context, name string, args ...string) (string, error) {
	out, err := runRaw(ctx, name, args...)
	return strings.TrimSpace(out), err
}

// runRaw runs a command and returns its standard output as it is. The
// command is killed when ctx ends.
func runRaw(ctx context.Context, name string, args ...string) (string, error) {
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return stdout.String(), fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}

func must(t *testing.T, ctx context.Context, name string, args ...string) string {
	t.Helper()
	out, err := run(ctx, name, args...)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// cluster is a kind cluster of one node, which runs kubectl itself: the test
// needs no kubectl on the host. ctx bounds every command.
type cluster struct {
	ctx  context.Context
	node string
}

func (c cluster) kubectlOutput(args ...string) (string, error) {
	out, err := c.kubectlRaw(args...)
	return strings.TrimSpace(out), err
}

func (c cluster) kubectlRaw(args ...string) (string, error) {
	return runRaw(c.ctx, "docker", append([]string{"exec", c.node, "kubectl", "--kubeconfig=/etc/kubernetes/admin.conf"}, args...)...)
}

func (c cluster) kubectl(t *testing.T, args ...string) string {
	t.Helper()
	out, err := c.kubectlOutput(args...)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// The scripts that the client pods run with bash, which the Envoy image has,
// with the host and the port of the server as $1 and $2.
const (
	connectScript = `exec 3<>"/dev/tcp/$1/$2"`
	// $3 is the path and $4 the Host header.
	getScript = connectScript + ` || exit 2
printf 'GET %s HTTP/1.1\r\nHost: %s\r\nConnection: close\r\n\r\n' "$3" "$4" >&3
cat <&3`
	// Until the file /run/load/stop exists, sends GET / for
	// www.example.com, on a new connection each, and prints the status line
	// of each response.
	loadScript = `end=$((SECONDS + 300))
while [ ! -e /run/load/stop ] && [ "$SECONDS" -lt "$end" ]; do
  if exec 3<>"/dev/tcp/$1/$2"; then
    printf 'GET / HTTP/1.1\r\nHost: www.example.com\r\nConnection: close\r\n\r\n' >&3
    if read -r -t 5 status <&3; then echo "${status%$'\r'}"; else echo "no response"; fi
    exec 3<&-
  else
    echo "no connection"
  fi
  sleep 0.05
done`
	// As loadScript, on one connection for as long as the server keeps it
	// open, as a load balancer or an ingress does: it opens a new one after
	// a response with "connection: close". It prints "connection" for each
	// connection that it opens.
	keepAliveScript = `trap '' PIPE
end=$((SECONDS + 300))
open=0
while [ ! -e /run/load/stop ] && [ "$SECONDS" -lt "$end" ]; do
  if [ "$open" = 0 ]; then
    if ! exec 3<>"/dev/tcp/$1/$2"; then echo "no connection"; sleep 0.05; continue; fi
    open=1
    echo connection
  fi
  if ! printf 'GET / HTTP/1.1\r\nHost: www.example.com\r\n\r\n' >&3; then
    echo "write failed"; exec 3<&-; open=0; continue
  fi
  if ! read -r -t 5 status <&3; then
    echo "no response"; exec 3<&-; open=0; continue
  fi
  echo "${status%$'\r'}"
  length=0
  close=0
  while read -r -t 5 line <&3; do
    line=${line%$'\r'}
    [ -z "$line" ] && break
    case "${line,,}" in
      content-length:*) length=${line#*: } ;;
      "connection: close") close=1 ;;
    esac
  done
  if [ "$length" -gt 0 ]; then read -r -t 5 -N "$length" body <&3; fi
  if [ "$close" = 1 ]; then exec 3<&-; open=0; fi
  sleep 0.05
done`
)

// connect opens a TCP connection from the client pod of namespace to host and
// port, within 3 seconds.
func (c cluster) connect(namespace, host, port string) error {
	_, err := c.kubectlOutput("exec", "-n", namespace, "client", "--", "timeout", "3", "bash", "-c", connectScript, "bash", host, port)
	return err
}

// get sends a GET request from the client pod of namespace, and returns the
// status and the body of the response.
func (c cluster) get(namespace, host, port, path, hostHeader string) (int, string, error) {
	out, err := c.kubectlRaw("exec", "-n", namespace, "client", "--", "timeout", "5", "bash", "-c", getScript, "bash", host, port, path, hostHeader)
	if err != nil {
		return 0, "", err
	}
	head, body, _ := strings.Cut(out, "\r\n\r\n")
	statusLine, _, _ := strings.Cut(head, "\r\n")
	fields := strings.Fields(statusLine)
	if len(fields) < 2 {
		return 0, "", fmt.Errorf("no status line in %q", out)
	}
	status, err := strconv.Atoi(fields[1])
	if err != nil {
		return 0, "", fmt.Errorf("status line %q", statusLine)
	}
	return status, body, nil
}

// poll sends the request until it gets an answer other than 503, which Envoy
// gives until it reaches tessera and the upstream, and returns it.
func (c cluster) poll(t *testing.T, namespace, host, port, path, hostHeader string) (int, string) {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	last := "no response"
	for time.Now().Before(deadline) {
		status, body, err := c.get(namespace, host, port, path, hostHeader)
		if err == nil && status != 503 {
			return status, body
		}
		if err != nil {
			last = err.Error()
		} else {
			last = fmt.Sprintf("status %d", status)
		}
		time.Sleep(time.Second)
	}
	t.Fatalf("GET %s:%s%s from the namespace %s: %s", host, port, path, namespace, last)
	return 0, ""
}

// checkRestarts fails when a container of the namespaces of tessera has
// restarted.
func (c cluster) checkRestarts(t *testing.T) {
	t.Helper()
	for _, namespace := range []string{"tessera", "edge"} {
		restarts := c.kubectl(t, "get", "pods", "--namespace", namespace, "--output", `jsonpath={range .items[*]}{.metadata.name}{range .status.initContainerStatuses[*]}{" "}{.name}={.restartCount}{end}{range .status.containerStatuses[*]}{" "}{.name}={.restartCount}{end}{"\n"}{end}`)
		for line := range strings.Lines(restarts) {
			for _, field := range strings.Fields(line)[1:] {
				if !strings.HasSuffix(field, "=0") {
					t.Errorf("namespace %s: a container restarted: %s", namespace, strings.TrimSpace(line))
				}
			}
		}
	}
}

// buildImage builds the image of a release from the Dockerfile of the
// repository, as the end-to-end test does, with a binary of the working tree
// for the platform of the Docker server. The end-to-end test keeps its own
// copy: a test package cannot import the helpers of another.
func buildImage(t *testing.T, ctx context.Context, tag string) {
	t.Helper()
	arch := must(t, ctx, "docker", "version", "--format", "{{.Server.Arch}}")
	buildContext := t.TempDir()
	for _, name := range []string{"LICENSE", "NOTICE", "THIRD_PARTY_LICENSES"} {
		data, err := os.ReadFile(filepath.Join(repoRoot, name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(buildContext, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	build := exec.CommandContext(ctx, "go", "build", "-trimpath", "-o", filepath.Join(buildContext, "linux", arch, "tessera"), "./cmd/tessera")
	build.Dir = repoRoot
	build.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux", "GOARCH="+arch)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	must(t, ctx, "docker", "build", "--quiet", "--platform", "linux/"+arch, "--file", filepath.Join(repoRoot, "Dockerfile"), "--tag", tag, buildContext)
	t.Cleanup(func() { _, _ = run(cleanupContext(t), "docker", "image", "rm", "--force", tag) })
}

// cleanupContext bounds a command of the cleanup, which runs after the
// context of the test has ended.
func cleanupContext(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	return ctx
}

// rootKustomization is what the test applies: the overlay of testdata, with
// the image built from the working tree and the example databases.
const rootKustomization = `apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization
resources:
  - internal/k8s/testdata
images:
  - name: ghcr.io/gtriggiano/tessera
    newName: %s
    newTag: %s
configMapGenerator:
  - name: geoip
    namespace: tessera
    files:
      - GeoLite2-City.mmdb=docs/examples/geo.mmdb
      - GeoLite2-ASN.mmdb=docs/examples/asn.mmdb
  - name: geoip
    namespace: edge
    files:
      - GeoLite2-City.mmdb=docs/examples/geo.mmdb
      - GeoLite2-ASN.mmdb=docs/examples/asn.mmdb
  - name: updates
    namespace: maxmind
    files:
      - updates/envoy.yaml
      - updates/GeoLite2-City.tar.gz
      - updates/GeoLite2-ASN.tar.gz
generatorOptions:
  disableNameSuffixHash: true
`

// updatedBuildEpoch is the build time of the databases that the fake of the
// update service serves: a week after the example databases.
const updatedBuildEpoch = mmdbtest.BuildEpoch + 7*86400

// updatesEnvoy is the configuration of the fake of the update service of
// MaxMind: the metadata of each edition, with the MD5 of its database, and its
// download, a tar.gz archive with the database, as geoipupdate requests them.
const updatesEnvoy = `static_resources:
  listeners:
    - name: updates
      address:
        socket_address: { address: 0.0.0.0, port_value: 8080 }
      filter_chains:
        - filters:
            - name: envoy.filters.network.http_connection_manager
              typed_config:
                "@type": type.googleapis.com/envoy.extensions.filters.network.http_connection_manager.v3.HttpConnectionManager
                stat_prefix: updates
                route_config:
                  max_direct_response_body_size_bytes: 1048576
                  virtual_hosts:
                    - name: all
                      domains: ["*"]
                      routes:%s
                http_filters:
                  - name: envoy.filters.http.router
                    typed_config:
                      "@type": type.googleapis.com/envoy.extensions.filters.http.router.v3.Router
`

const updatesRoutes = `
                        - match:
                            path: /geoip/updates/metadata
                            query_parameters:
                              - name: edition_id
                                string_match: { exact: %[1]s }
                          direct_response:
                            status: 200
                            body: { inline_string: '{"databases":[{"edition_id":"%[1]s","md5":"%[2]s","date":"%[3]s"}]}' }
                        - match: { path: /geoip/databases/%[1]s/download }
                          direct_response:
                            status: 200
                            body: { filename: /etc/envoy/%[1]s.tar.gz }
                          response_headers_to_add:
                            - header: { key: last-modified, value: "%[4]s" }`

// writeUpdates writes into dir the configuration of the fake of the update
// service and its archives, and returns the MD5 of each database by edition.
func writeUpdates(t *testing.T, dir string) map[string]string {
	t.Helper()
	built := time.Unix(updatedBuildEpoch, 0).UTC()
	city, asn := mmdbtest.CityDatabase(6), mmdbtest.ASNDatabase()
	city.BuildEpoch, asn.BuildEpoch = updatedBuildEpoch, updatedBuildEpoch
	sums := map[string]string{}
	routes := ""
	for edition, writer := range map[string]*mmdbtest.Writer{"GeoLite2-City": city, "GeoLite2-ASN": asn} {
		database, err := writer.Bytes()
		if err != nil {
			t.Fatal(err)
		}
		sum := md5.Sum(database)
		sums[edition] = hex.EncodeToString(sum[:])
		var archive bytes.Buffer
		gz := gzip.NewWriter(&archive)
		tw := tar.NewWriter(gz)
		name := fmt.Sprintf("%s_%s/%s.mmdb", edition, built.Format("20060102"), edition)
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(database)), ModTime: built, Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(database); err != nil {
			t.Fatal(err)
		}
		if err := tw.Close(); err != nil {
			t.Fatal(err)
		}
		if err := gz.Close(); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, edition+".tar.gz"), archive.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		routes += fmt.Sprintf(updatesRoutes, edition, sums[edition], built.Format(time.DateOnly), built.Format(time.RFC1123))
	}
	if err := os.WriteFile(filepath.Join(dir, "envoy.yaml"), fmt.Appendf(nil, updatesEnvoy, routes), 0o644); err != nil {
		t.Fatal(err)
	}
	return sums
}

// TestKubernetesExamples applies the two topologies of
// docs/examples/kubernetes/ to a kind cluster, waits for their pods to be
// ready, sends requests through each Envoy, checks what the NetworkPolicies
// let through and that a failed update of the databases keeps the pods
// ready, and restarts both topologies while it sends requests.
func TestKubernetesExamples(t *testing.T) {
	kind, nodeImage := os.Getenv("KIND"), os.Getenv("KIND_NODE_IMAGE")
	if kind == "" || nodeImage == "" {
		t.Fatal("KIND and KIND_NODE_IMAGE are not set: run make test-k8s")
	}
	// Every command ends 3 minutes before the timeout of go test: a command
	// that hangs fails the test, whose cleanup then dumps the diagnostics
	// and deletes the cluster. The panic of the timeout would skip them.
	ctx := context.Background()
	if deadline, ok := t.Deadline(); ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, deadline.Add(-3*time.Minute))
		defer cancel()
	}
	suffix := fmt.Sprintf("%d-%d", os.Getpid(), time.Now().UnixNano()%1e6)

	const repository = "tessera-k8s"
	image := repository + ":" + suffix
	buildImage(t, ctx, image)

	// A kubeconfig of its own: kind leaves the one of the user alone.
	name := "tessera-k8s-" + suffix
	kubeconfig := filepath.Join(t.TempDir(), "kubeconfig")
	t.Logf("creating the kind cluster %s", name)
	c := cluster{ctx: ctx, node: name + "-control-plane"}
	t.Cleanup(func() {
		if t.Failed() {
			diagnostics := cluster{ctx: cleanupContext(t), node: c.node}
			for _, args := range [][]string{
				{"get", "pods", "--all-namespaces", "--output", "wide"},
				{"describe", "pods", "--namespace", "tessera"},
				{"describe", "pods", "--namespace", "edge"},
				{"logs", "--namespace", "tessera", "--selector", "app.kubernetes.io/name=tessera", "--all-containers", "--tail", "50"},
				{"logs", "--namespace", "edge", "--selector", "app.kubernetes.io/name=envoy", "--all-containers", "--tail", "50"},
			} {
				out, err := diagnostics.kubectlOutput(args...)
				t.Logf("kubectl %s:\n%s %v", strings.Join(args, " "), out, err)
			}
		}
		if _, err := run(cleanupContext(t), kind, "delete", "cluster", "--name", name, "--kubeconfig", kubeconfig); err != nil {
			t.Error(err)
		}
	})
	must(t, ctx, kind, "create", "cluster", "--name", name, "--image", nodeImage, "--kubeconfig", kubeconfig, "--wait", "3m")
	must(t, ctx, kind, "load", "docker-image", image, "--name", name)

	// The examples, the overlay and the databases, at the same paths as in
	// the repository, in the node.
	dir := t.TempDir()
	for _, path := range []string{filepath.Join("docs", "examples"), filepath.Join("internal", "k8s", "testdata")} {
		if err := os.CopyFS(filepath.Join(dir, path), os.DirFS(filepath.Join(repoRoot, path))); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "kustomization.yaml"), fmt.Appendf(nil, rootKustomization, repository, suffix), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "updates"), 0o755); err != nil {
		t.Fatal(err)
	}
	sums := writeUpdates(t, filepath.Join(dir, "updates"))
	must(t, ctx, "docker", "cp", dir+string(filepath.Separator)+".", c.node+":/tessera")
	t.Log(c.kubectl(t, "apply", "--kustomize", "/tessera"))

	for _, d := range []struct{ namespace, deployment string }{
		{"tessera", "tessera"},
		{"edge", "envoy"},
		{"edge", "upstream"},
		{"envoy", "envoy"},
		{"envoy", "upstream"},
		{"maxmind", "updates"},
	} {
		c.kubectl(t, "rollout", "status", "--namespace", d.namespace, "deployment/"+d.deployment, "--timeout", "5m")
	}
	for _, namespace := range []string{"monitoring", "other"} {
		c.kubectl(t, "wait", "--namespace", namespace, "--for", "condition=Ready", "pod/client", "--timeout", "5m")
	}
	t.Run("restarts after the start", c.checkRestarts)

	t.Run("requests", func(t *testing.T) {
		for _, envoy := range []struct{ name, host string }{
			{"next to Envoy", "envoy.edge.svc.cluster.local"},
			{"central service", "envoy.envoy.svc.cluster.local"},
		} {
			// The policy allows the public site, and answers 404 for the
			// admin pages outside the office: a status that only a decision
			// of tessera gives, since Envoy answers 503 when it gets none.
			status, body := c.poll(t, "other", envoy.host, "80", "/", "www.example.com")
			if status != 200 || body != "upstream\n" {
				t.Errorf("%s: GET /: %d %q, want 200 from the upstream", envoy.name, status, body)
			}
			status, body = c.poll(t, "other", envoy.host, "80", "/admin/users", "www.example.com")
			if status != 404 || body != "" {
				t.Errorf("%s: GET /admin/users: %d %q, want tessera's 404 with an empty body", envoy.name, status, body)
			}
		}
		for _, l := range []struct{ namespace, selector string }{
			{"tessera", "app.kubernetes.io/name=tessera"},
			{"edge", "app.kubernetes.io/name=envoy"},
		} {
			logs := c.kubectl(t, "logs", "--namespace", l.namespace, "--selector", l.selector, "--container", "tessera", "--tail", "-1")
			for _, event := range []string{" msg=database_loaded database=geo ", " msg=database_loaded database=asn ", " msg=ready"} {
				if !strings.Contains(logs, event) {
					t.Errorf("namespace %s: no%s event in the logs of tessera:\n%s", l.namespace, event, logs)
				}
			}
		}
	})

	t.Run("network policies", func(t *testing.T) {
		pod := c.kubectl(t, "get", "pods", "--namespace", "edge", "--selector", "app.kubernetes.io/name=envoy", "--output", "jsonpath={.items[0].status.podIP}")
		central := "tessera.tessera.svc.cluster.local"
		for _, tc := range []struct {
			what, from, host, port string
			open                   bool
		}{
			{"the admin listener of the central service", "monitoring", central, "9090", true},
			{"the admin listener of the central service", "other", central, "9090", false},
			{"the gRPC listener of the central service", "monitoring", central, "9001", false},
			{"the gRPC listener of the central service", "other", central, "9001", false},
			{"the admin listener next to Envoy", "monitoring", pod, "9090", true},
			{"the admin listener next to Envoy", "other", pod, "9090", false},
			{"the gRPC listener next to Envoy", "monitoring", pod, "9001", false},
			{"the admin interface of Envoy", "monitoring", pod, "9901", false},
			{"Envoy next to tessera", "other", pod, "8080", true},
		} {
			err := c.connect(tc.from, tc.host, tc.port)
			if tc.open && err != nil {
				t.Errorf("%s, from the namespace %s: %v", tc.what, tc.from, err)
			}
			if !tc.open && err == nil {
				t.Errorf("%s, from the namespace %s: the connection opens", tc.what, tc.from)
			}
		}
		status, body, err := c.get("monitoring", central, "9090", "/readyz", central)
		if err != nil || status != 200 || body != "ready\n" {
			t.Errorf("GET /readyz of the central service from the namespace monitoring: %d %q %v", status, body, err)
		}
	})

	// Next to Envoy, the overlay makes the container geoipupdate try an
	// update every 5 seconds against an address where nothing listens: it
	// fails on the connection, after it has taken its lock file in the volume
	// of the databases. The container keeps running, and the pods stay ready
	// with the databases they read at startup.
	t.Run("failed updates", func(t *testing.T) {
		const selector = "app.kubernetes.io/name=envoy"
		pods := strings.Fields(c.kubectl(t, "get", "pods", "--namespace", "edge", "--selector", selector, "--output", "jsonpath={.items[*].metadata.name}"))
		for _, pod := range pods {
			deadline := time.Now().Add(60 * time.Second)
			for {
				logs := c.kubectl(t, "logs", "--namespace", "edge", pod, "--container", "geoipupdate")
				// Errors that geoipupdate prints without --verbose, such as
				// "initializing file lock: creating lock file directory: mkdir
				// /usr/local/share/GeoIP: read-only file system" without
				// GEOIPUPDATE_DB_DIR on amd64, and "md5 of new database (…)
				// does not match expected md5 (…)".
				for _, wrong := range []string{"read-only file system", "permission denied", "mkdir", "lock file", "no such file"} {
					if strings.Contains(logs, wrong) {
						t.Fatalf("edge/%s: geoipupdate fails on the file system (%q):\n%s", pod, wrong, logs)
					}
				}
				if strings.Count(logs, "connect: connection refused") >= 2 && strings.Count(logs, "geoipupdate failed: the databases in use stay") >= 2 {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("edge/%s: geoipupdate did not fail twice on the connection:\n%s", pod, logs)
				}
				time.Sleep(2 * time.Second)
			}
		}
		c.kubectl(t, "wait", "--namespace", "edge", "--for", "condition=Ready", "pod", "--selector", selector, "--timeout", "10s")
		c.checkRestarts(t)
	})

	// In the central service, the overlay makes the container geoipupdate
	// update the databases every 5 seconds from the fake of the update
	// service, which serves newer ones: geoipupdate writes them to the volume,
	// and tessera reads them at its next check, without a restart.
	t.Run("updated databases", func(t *testing.T) {
		const selector = "app.kubernetes.io/name=tessera"
		built := time.Unix(updatedBuildEpoch, 0).UTC().Format(time.RFC3339)
		pods := strings.Fields(c.kubectl(t, "get", "pods", "--namespace", "tessera", "--selector", selector, "--output", "jsonpath={.items[*].metadata.name}"))
		for _, pod := range pods {
			// The first check of tessera comes enrichment.geo.refresh, 1m,
			// after it is ready.
			deadline := time.Now().Add(150 * time.Second)
			for {
				updates := c.kubectl(t, "logs", "--namespace", "tessera", pod, "--container", "geoipupdate")
				// The errors of geoipupdate, as next to Envoy.
				for _, wrong := range []string{"read-only file system", "permission denied", "mkdir", "lock file", "md5 of new database"} {
					if strings.Contains(updates, wrong) {
						t.Fatalf("tessera/%s: geoipupdate fails (%q):\n%s", pod, wrong, updates)
					}
				}
				logs := c.kubectl(t, "logs", "--namespace", "tessera", pod, "--container", "tessera")
				written := strings.Contains(updates, `"new_hash":"`+sums["GeoLite2-City"]+`"`) && strings.Contains(updates, `"new_hash":"`+sums["GeoLite2-ASN"]+`"`)
				read := strings.Contains(logs, " msg=database_loaded database=geo database_type=GeoIP2-City build_time="+built+" ") &&
					strings.Contains(logs, " msg=database_loaded database=asn database_type=GeoLite2-ASN build_time="+built+" ")
				if written && read {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("tessera/%s: the databases of %s were not updated (written %v, read %v).\ngeoipupdate:\n%s\ntessera:\n%s", pod, built, written, read, updates, logs)
				}
				time.Sleep(3 * time.Second)
			}
		}
		c.checkRestarts(t)
	})

	// A rolling restart of each topology while a client sends requests
	// through Envoy, on a new connection each and on persistent connections:
	// a pod that stops takes no request with it, so every request reaches
	// the upstream.
	//
	// A stopping pod keeps accepting new connections for about 20 seconds:
	// the 15-second wait and the 5-second drain of the preStop hook of Envoy,
	// and the server.drain_delay of the central service. A kube-proxy that
	// updates the rules of the node later than that still sends connections
	// to a pod that has stopped. Such a red run shows "no connection" next to
	// Envoy, after a hang of about two minutes, and 503 on the central
	// service: check how busy the runner was before you suspect the
	// manifests.
	t.Run("rollout", func(t *testing.T) {
		type result struct {
			name   string
			counts map[string]int
			err    error
		}
		envoys := []struct{ name, host, namespace, deployment string }{
			{"next to Envoy", "envoy.edge.svc.cluster.local", "edge", "envoy"},
			{"central service", "envoy.envoy.svc.cluster.local", "tessera", "tessera"},
		}
		loads := []struct{ name, script string }{
			{"a connection each", loadScript},
			{"persistent connections", keepAliveScript},
		}
		results := make(chan result, len(envoys)*len(loads))
		for _, e := range envoys {
			for _, l := range loads {
				go func() {
					out, err := c.kubectlOutput("exec", "-n", "other", "client", "--", "bash", "-c", l.script, "bash", e.host, "80")
					counts := map[string]int{}
					for line := range strings.Lines(out) {
						counts[strings.TrimSpace(line)]++
					}
					results <- result{e.name + ", " + l.name, counts, err}
				}()
			}
		}
		time.Sleep(3 * time.Second)
		for _, e := range envoys {
			c.kubectl(t, "rollout", "restart", "--namespace", e.namespace, "deployment/"+e.deployment)
		}
		for _, e := range envoys {
			c.kubectl(t, "rollout", "status", "--namespace", e.namespace, "deployment/"+e.deployment, "--timeout", "5m")
		}
		// The pods that stop finish their shutdown after the rollout, within
		// their grace period of 45 seconds.
		time.Sleep(45 * time.Second)
		c.kubectl(t, "exec", "-n", "other", "client", "--", "touch", "/run/load/stop")
		for range envoys {
			for range loads {
				r := <-results
				if r.err != nil {
					t.Errorf("%s: %v", r.name, r.err)
				}
				ok, connections := r.counts["HTTP/1.1 200 OK"], r.counts["connection"]
				delete(r.counts, "connection")
				if ok == 0 || len(r.counts) != 1 {
					t.Errorf("%s: responses during the rollout: %v, want only HTTP/1.1 200 OK", r.name, r.counts)
				} else if connections > 0 {
					t.Logf("%s: %d requests during the rollout on %d connections, all 200", r.name, ok, connections)
				} else {
					t.Logf("%s: %d requests during the rollout, all 200", r.name, ok)
				}
			}
		}
	})

	t.Run("restarts after the rollout", c.checkRestarts)
}
