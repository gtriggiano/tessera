//go:build e2e && load

package e2e

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gtriggiano/tessera/internal/enrichment"
	"github.com/gtriggiano/tessera/internal/mmdbtest"
)

const mebibyte = 1 << 20

// The rule of "Size the memory", in docs/guide/kubernetes.md, with the
// memory of an entry that docs/reference/configuration.md gives. TestLoad
// computes GOMEMLIMIT and the memory limits of its configurations with it,
// and checks under a real memory limit that tessera stays within them: a
// change here goes with the guide.
const (
	ruleTessera    = 42 * mebibyte // tessera itself, 30 MiB, and its queues, 12 MiB
	ruleCIDREntry  = 70            // bytes, at most, for an entry of a cidr set
	ruleVertex     = 18            // bytes for a vertex of small polygons
	ruleCacheEntry = 400           // bytes for an entry of the user-agent cache
	ruleSeries     = 1500          // bytes, at most, for a series of a custom metric
	ruleWithout    = 2.5           // the limit without GOMEMLIMIT, times the data at the peak
	ruleGOMEMLIMIT = 1.3           // GOMEMLIMIT, times the data at the peak
	ruleLimitShare = 1.25          // the limit with GOMEMLIMIT, times GOMEMLIMIT,
	ruleLimitFloor = 96 * mebibyte // or GOMEMLIMIT plus this, whichever is larger
)

// loadProfile is a configuration of tessera that TestLoad runs, with the
// memory that the rule gives it.
type loadProfile struct {
	name      string // representative or small
	config    string // its file in testdata
	refreshed int    // the files that a refresh of the second version replaces
	// peak is the data at the peak, by the rule: the data, and a second
	// copy of every database and every set read from a file.
	peak float64
}

// mibUp returns bytes in MiB, rounded up.
func mibUp(bytes float64) int64 { return int64(math.Ceil(bytes / mebibyte)) }

// gomemlimit returns the GOMEMLIMIT of the rule, in MiB.
func (p loadProfile) gomemlimit() int64 { return mibUp(ruleGOMEMLIMIT * p.peak) }

// limit returns the memory limit of the rule, in MiB, with GOMEMLIMIT when
// with is true, and without it otherwise.
func (p loadProfile) limit(with bool) int64 {
	if !with {
		return mibUp(ruleWithout * p.peak)
	}
	g := float64(p.gomemlimit()) * mebibyte
	return mibUp(max(g+ruleLimitFloor, ruleLimitShare*g))
}

// loadSettings are the settings of TestLoad, from the environment.
type loadSettings struct {
	rates       []float64     // LOAD_RATES: the request rates, per second
	refreshRate float64       // LOAD_REFRESH_RATE: the rate during the refresh
	warmup      time.Duration // LOAD_WARMUP: before each measurement window
	duration    time.Duration // LOAD_DURATION: of each measurement window
	repeat      int           // LOAD_REPEAT: the runs of each configuration, 0 for none
	memoryLimit string        // LOAD_GOMEMLIMIT: GOMEMLIMIT of the second configuration: rule, off or a value
	limits      bool          // LOAD_LIMITS: off skips the runs under a memory limit
	output      string        // LOAD_OUTPUT: a file for the results, in JSON
}

func readLoadSettings(t *testing.T) loadSettings {
	t.Helper()
	get := func(name, fallback string) string {
		if v := os.Getenv(name); v != "" {
			return v
		}
		return fallback
	}
	s := loadSettings{memoryLimit: get("LOAD_GOMEMLIMIT", "rule"), limits: get("LOAD_LIMITS", "on") != "off", output: os.Getenv("LOAD_OUTPUT")}
	rate := func(name, value string) float64 {
		r, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
		if err != nil || r <= 0 {
			t.Fatalf("%s: %q is not a rate", name, value)
		}
		return r
	}
	for _, field := range strings.Split(get("LOAD_RATES", "1000,4000,8000"), ",") {
		s.rates = append(s.rates, rate("LOAD_RATES", field))
	}
	s.refreshRate = rate("LOAD_REFRESH_RATE", get("LOAD_REFRESH_RATE", fmt.Sprint(s.rates[len(s.rates)/2])))
	var err error
	if s.warmup, err = time.ParseDuration(get("LOAD_WARMUP", "10s")); err != nil {
		t.Fatalf("LOAD_WARMUP: %v", err)
	}
	if s.duration, err = time.ParseDuration(get("LOAD_DURATION", "30s")); err != nil {
		t.Fatalf("LOAD_DURATION: %v", err)
	}
	if s.repeat, err = strconv.Atoi(get("LOAD_REPEAT", "3")); err != nil || s.repeat < 0 {
		t.Fatalf("LOAD_REPEAT: %q is not a number of runs", get("LOAD_REPEAT", "3"))
	}
	return s
}

// TestLoad measures tessera under load through Envoy, in Docker, with the
// representative configuration of testdata/load.yaml: the time of a decision
// from tessera_decision_duration_seconds, the time of the call to tessera as
// Envoy measures it, the time of a request as the client sees it, the CPU of
// tessera, and its memory: after a startup with files written long before
// and with files just written, which tessera reads again at its first check,
// under load, and during a refresh of the set and of both databases under
// load; then the same with GOMEMLIMIT. Each run starts a new tessera and a
// new Envoy. Then it runs the startup and the refresh of the representative
// configuration and of a small one, testdata/load-small.yaml, under the
// memory limits of the rule of the guide, without and with GOMEMLIMIT, and
// fails when the kernel kills tessera. It reports the results with t.Log,
// the median and the range of the runs of each measure: make bench-load runs
// it, with the e2e and load build tags.
func TestLoad(t *testing.T) {
	settings := readLoadSettings(t)
	e := setUp(t)
	data := newLoadData(t, e)
	representative, small := data.profiles[0], data.profiles[1]
	for _, p := range data.profiles {
		t.Logf("%s: data at the peak %.1f MiB by the rule: GOMEMLIMIT %dMiB and a limit of %d MiB, or a limit of %d MiB without GOMEMLIMIT", p.name, p.peak/mebibyte, p.gomemlimit(), p.limit(true), p.limit(false))
	}

	// The load generator and the memory sampler, for the platform of the
	// Docker server, which run from the image of tessera.
	arch := docker(t, "version", "--format", "{{.Server.Arch}}")
	tools := t.TempDir()
	if err := os.Chmod(tools, 0o755); err != nil {
		t.Fatal(err)
	}
	build := exec.Command("go", "build", "-trimpath", "-o", filepath.Join(tools, "loadgen"), "./internal/e2e/loadgen")
	build.Dir = repoRoot
	build.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux", "GOARCH="+arch)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	requests, err := json.Marshal(data.requests)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tools, "requests.json"), requests, 0o644); err != nil {
		t.Fatal(err)
	}

	limits := []string{""}
	switch settings.memoryLimit {
	case "off":
	case "rule":
		limits = append(limits, fmt.Sprintf("%dMiB", representative.gomemlimit()))
	default:
		limits = append(limits, settings.memoryLimit)
	}
	var order []string
	results := map[string][]map[string]float64{}
	ok := true
runs:
	for _, limit := range limits {
		configuration := "GOMEMLIMIT unset"
		if limit != "" {
			configuration = "GOMEMLIMIT=" + limit
		}
		order = append(order, configuration)
		for run := 1; run <= settings.repeat; run++ {
			ok = t.Run(fmt.Sprintf("%s/run-%d", strings.ReplaceAll(configuration, " ", "-"), run), func(t *testing.T) {
				l := &loadRun{e: e, data: data, profile: representative, tools: tools, settings: settings, memoryLimit: limit, results: map[string]float64{}}
				l.measure(t)
				results[configuration] = append(results[configuration], l.results)
			})
			if !ok {
				break runs
			}
		}
	}
	if ok && settings.limits {
	limits:
		for _, p := range []loadProfile{representative, small} {
			for _, with := range []bool{false, true} {
				l := &loadRun{e: e, data: data, profile: p, tools: tools, settings: settings, containerLimit: p.limit(with), freshRefresh: true, results: map[string]float64{}}
				configuration := fmt.Sprintf("%s, memory limit %d MiB, GOMEMLIMIT unset", p.name, l.containerLimit)
				if with {
					l.memoryLimit = fmt.Sprintf("%dMiB", p.gomemlimit())
					configuration = fmt.Sprintf("%s, memory limit %d MiB, GOMEMLIMIT=%s", p.name, l.containerLimit, l.memoryLimit)
				}
				order = append(order, configuration)
				if !t.Run(strings.ReplaceAll("limit/"+configuration, " ", "-"), func(t *testing.T) {
					l.validate(t)
					results[configuration] = append(results[configuration], l.results)
				}) {
					break limits
				}
			}
		}
	}
	reportLoad(t, order, results)
	if settings.output != "" {
		out, err := json.MarshalIndent(results, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(settings.output, out, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// reportLoad logs, for each configuration, in order, the median and the
// range of each measure over its runs.
func reportLoad(t *testing.T, order []string, results map[string][]map[string]float64) {
	t.Helper()
	for _, configuration := range order {
		runs := results[configuration]
		if len(runs) == 0 {
			continue
		}
		var names []string
		for _, run := range runs {
			for name := range run {
				if !slices.Contains(names, name) {
					names = append(names, name)
				}
			}
		}
		slices.Sort(names)
		var b strings.Builder
		fmt.Fprintf(&b, "%s, %d runs: median [min, max]\n", configuration, len(runs))
		for _, name := range names {
			var values []float64
			for _, run := range runs {
				if v, ok := run[name]; ok {
					values = append(values, v)
				}
			}
			slices.Sort(values)
			fmt.Fprintf(&b, "  %-70s %10.1f [%.1f, %.1f]\n", name, median(values), values[0], values[len(values)-1])
		}
		t.Log(b.String())
	}
}

func median(sorted []float64) float64 {
	n := len(sorted)
	if n%2 == 1 {
		return sorted[n/2]
	}
	return (sorted[n/2-1] + sorted[n/2]) / 2
}

// runTail is run for a container whose log is long, as those of tessera and
// of the memory sampler: when the test fails, it logs only the end of it.
func (e *environment) runTail(t *testing.T, name string, args ...string) string {
	t.Helper()
	container := name + "-" + e.suffix
	docker(t, append([]string{"run", "--detach", "--name", container, "--network", e.network}, args...)...)
	t.Cleanup(func() {
		if t.Failed() {
			logs, _ := exec.Command("docker", "logs", "--tail", "40", container).CombinedOutput()
			t.Logf("the end of the log of %s:\n%s", name, logs)
		}
		_, _ = dockerOutput("rm", "--force", container)
	})
	return container
}

// loadData is what TestLoad mounts in tessera, and the requests that the load
// generator sends. The files are in Docker volumes, on the disk of the Docker
// server, as on the disk of a node: the volume of the files that tessera
// reads, which the container files mounts at /data and tessera at
// /etc/tessera/data, and the volume of their two versions, first and second,
// in /stage of the container files.
type loadData struct {
	files    string // the container that holds both volumes
	volume   string // the volume of the files that tessera reads
	secondDB string // the build time of the second version of the databases
	requests []loadRequest
	profiles []loadProfile // representative, then small
}

// loadRequest is a request of the file of the load generator.
type loadRequest struct {
	Method      string            `json:"method"`
	Host        string            `json:"host"`
	Path        string            `json:"path"`
	Headers     map[string]string `json:"headers"`
	UniqueAgent bool              `json:"unique_agent,omitempty"`
}

// newLoadData generates the files and copies them into the volumes. The
// first version holds a cidr set of 100,000 networks, the databases as large
// as GeoLite2 City and ASN and 10,000 geofences, which the representative
// configuration reads, and a cidr set of 1,000 networks, which the small one
// reads with the ASN database; the second version holds other sets and the
// same databases, a day younger. It generates the requests too, and the
// profiles of both configurations.
func newLoadData(t *testing.T, e *environment) *loadData {
	t.Helper()
	const day = 86400
	d := &loadData{volume: "tessera-load-data-" + e.suffix, secondDB: time.Unix(mmdbtest.BuildEpoch+day, 0).UTC().Format(time.RFC3339)}
	dir := t.TempDir()
	sizes := map[string]float64{}
	write := func(version, name string, content []byte) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(dir, version), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, version, name), content, 0o644); err != nil {
			t.Fatal(err)
		}
		sizes[name] = float64(len(content))
	}
	var citySample []netip.Prefix
	var asnDatabase []byte
	for _, db := range []struct {
		name string
		at   func(uint64) ([]byte, []netip.Prefix, error)
	}{{"GeoLite2-City.mmdb", mmdbtest.LargeCityDatabaseAt}, {"GeoLite2-ASN.mmdb", mmdbtest.LargeASNDatabaseAt}} {
		for version, epoch := range map[string]uint64{"first": mmdbtest.BuildEpoch, "second": mmdbtest.BuildEpoch + day} {
			content, sample, err := db.at(epoch)
			if err != nil {
				t.Fatal(err)
			}
			write(version, db.name, content)
			switch db.name {
			case "GeoLite2-City.mmdb":
				citySample = sample
			default:
				asnDatabase = content
			}
		}
	}
	blocked := loadSet(100_000, 1)
	write("first", "blocked.txt", []byte(strings.Join(blocked, "\n")+"\n"))
	write("second", "blocked.txt", []byte(strings.Join(loadSet(100_000, 2), "\n")+"\n"))
	geofences, vertices := loadGeofences(10_000)
	write("first", "closed.geojson", geofences)
	write("first", "small.txt", []byte(strings.Join(loadSet(1_000, 3), "\n")+"\n"))
	write("second", "small.txt", []byte(strings.Join(loadSet(1_000, 4), "\n")+"\n"))
	d.requests = loadRequests(citySample, blocked)

	// The clients of the requests in the ASN database, and in the two
	// autonomous systems that the rule hosting denies.
	asn, err := enrichment.Parse(enrichment.ASN, asnDatabase)
	if err != nil {
		t.Fatal(err)
	}
	var found, hosting int
	for _, r := range d.requests {
		record, err := asn.ASN(netip.MustParseAddr(r.Headers["x-forwarded-for"]))
		if err != nil {
			t.Fatal(err)
		}
		if record.Found {
			found++
		}
		if record.Number == 64508 || record.Number == 64509 {
			hosting++
		}
	}
	t.Logf("requests: %d, clients in the ASN database %.1f%%, in AS 64508 and 64509 %.1f%%", len(d.requests), 100*float64(found)/float64(len(d.requests)), 100*float64(hosting)/float64(len(d.requests)))

	// The data of each configuration, by the rule: the databases, the sets,
	// the areas, the cache of 10,000 entries and the 1,700 series of
	// load.yaml, and tessera; at the peak, a second copy of the databases
	// and of the sets and areas read from a file.
	databases := sizes["GeoLite2-City.mmdb"] + sizes["GeoLite2-ASN.mmdb"]
	files := databases + 100_000*ruleCIDREntry + float64(vertices)*ruleVertex
	d.profiles = []loadProfile{
		{name: "representative", config: "load.yaml", refreshed: 3, peak: ruleTessera + 10_000*ruleCacheEntry + 1_700*ruleSeries + 2*files},
		{name: "small", config: "load-small.yaml", refreshed: 2, peak: ruleTessera + 2*(sizes["GeoLite2-ASN.mmdb"]+1_000*ruleCIDREntry)},
	}

	// The volumes go after the container files, which uses them.
	stage := "tessera-load-stage-" + e.suffix
	for _, volume := range []string{d.volume, stage} {
		docker(t, "volume", "create", volume)
		t.Cleanup(func() { _, _ = dockerOutput("volume", "rm", "--force", volume) })
	}
	d.files = e.run(t, "files", "--volume", stage+":/stage", "--volume", d.volume+":/data", "--entrypoint", "sleep", e.envoy, "infinity")
	for _, version := range []string{"first", "second"} {
		docker(t, "cp", filepath.Join(dir, version), d.files+":/stage/")
	}
	docker(t, "exec", d.files, "chmod", "-R", "a+rX", "/stage", "/data")
	return d
}

// stage copies the files of version, first or second, next to the files
// that tessera reads, under hidden names.
func (d *loadData) stage(t *testing.T, version string) {
	t.Helper()
	docker(t, "exec", d.files, "sh", "-c", `cd /stage/`+version+` && for f in *; do cp "$f" "/data/.$f.new"; done`)
}

// swap renames the staged files of version over the files that tessera
// reads, as a tool that updates them does. With fresh, it first sets their
// modification time to now, as a tool that writes a file and renames it at
// once leaves it: tessera then reads each file again at its next check.
func (d *loadData) swap(t *testing.T, version string, fresh bool) {
	t.Helper()
	touch := ""
	if fresh {
		touch = `for f in *; do touch "/data/.$f.new"; done && `
	}
	docker(t, "exec", d.files, "sh", "-c", `cd /stage/`+version+` && `+touch+`for f in *; do mv "/data/.$f.new" "/data/$f"; done`)
}

// touch sets the modification time of the files that tessera reads to when,
// such as "now" or "1 minute ago". tessera reads a file again at its first
// check when the file was modified less than 2 seconds before tessera read
// it.
func (d *loadData) touch(t *testing.T, when string) {
	t.Helper()
	docker(t, "exec", d.files, "sh", "-c", `touch -d "`+when+`" /data/*`)
}

// loadSet returns n distinct networks, the same for the same seed, generated
// as in the benchmarks of a decision: 60% IPv4 addresses, 24.9% IPv4 /24
// networks, 0.1% IPv4 networks from /16 to /23, all in 240.0.0.0/4, reserved
// for future use, 12% IPv6 /64 networks and 3% IPv6 /48 networks, in
// 2001:db8::/32.
func loadSet(n int, seed uint64) []string {
	r := rand.New(rand.NewPCG(2026, seed))
	values := make([]string, 0, n)
	seen := make(map[string]struct{}, n)
	v4 := func(bits int) netip.Prefix {
		var a [4]byte
		binary.BigEndian.PutUint32(a[:], 0xf0000000|r.Uint32N(1<<28))
		return netip.PrefixFrom(netip.AddrFrom4(a), bits).Masked()
	}
	v6 := func(bits int) netip.Prefix {
		a := [16]byte{0x20, 0x01, 0x0d, 0xb8}
		binary.BigEndian.PutUint32(a[4:], r.Uint32())
		binary.BigEndian.PutUint64(a[8:], r.Uint64())
		return netip.PrefixFrom(netip.AddrFrom16(a), bits).Masked()
	}
	for len(values) < n {
		var p netip.Prefix
		switch x := r.IntN(1000); {
		case x < 600:
			p = v4(32)
		case x < 849:
			p = v4(24)
		case x < 850:
			p = v4(16 + r.IntN(8))
		case x < 970:
			p = v6(64)
		default:
			p = v6(48)
		}
		v := p.String()
		if p.IsSingleIP() {
			v = p.Addr().String()
		}
		if _, ok := seen[v]; !ok {
			seen[v] = struct{}{}
			values = append(values, v)
		}
	}
	return values
}

// loadGeofences returns a GeoJSON document of n geofences around places of
// the world, from 55 degrees south to 70 degrees north, as a store locator
// exports them: circles of 0.5 to 5 km of radius, of 32 to 64 vertices,
// written with six decimals, as in the benchmarks of a decision. It returns
// the document and the number of its vertices.
func loadGeofences(n int) ([]byte, int) {
	r := rand.New(rand.NewPCG(2026, 51))
	doc := []byte(`{"type":"FeatureCollection","features":[`)
	total := 0
	for i := range n {
		lat, lon := -55+r.Float64()*125, -179+r.Float64()*358
		km, vertices := 0.5+r.Float64()*4.5, 32+r.IntN(33)
		total += vertices
		dLat, dLon := km/111.32, km/(111.32*math.Cos(lat*math.Pi/180))
		if i > 0 {
			doc = append(doc, ',')
		}
		doc = fmt.Appendf(doc, `{"type":"Feature","properties":{"name":"store-%d"},"geometry":{"type":"Polygon","coordinates":[[`, i+1)
		for v := 0; v <= vertices; v++ {
			angle := 2 * math.Pi * float64(v%vertices) / float64(vertices)
			if v > 0 {
				doc = append(doc, ',')
			}
			doc = fmt.Appendf(doc, "[%.6f,%.6f]", lon+dLon*math.Cos(angle), lat+dLat*math.Sin(angle))
		}
		doc = append(doc, "]]}}"...)
	}
	return append(doc, "]}"...), total
}

// loadAgents returns n distinct user-agent headers of browsers, the same at
// every run: Chrome, Edge and Firefox on computers and phones, and Safari on
// the iPhone, with versions drawn at random.
func loadAgents(n int) []string {
	formats := []string{
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/%d.0.%d.%d Safari/537.36",
		"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/%d.0.%d.%d Safari/537.36",
		"Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/%d.0.%d.%d Mobile Safari/537.36",
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36 Edg/%d.0.%d.%d",
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:%[1]d.0) Gecko/20100101 Firefox/%[1]d.%[2]d.%[3]d",
		"Mozilla/5.0 (iPhone; CPU iPhone OS 17_6 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/%d.%d.%d Mobile/15E148 Safari/604.1",
	}
	r := rand.New(rand.NewPCG(2026, 41))
	seen := make(map[string]struct{}, n)
	agents := make([]string, 0, n)
	for len(agents) < n {
		f := formats[r.IntN(len(formats))]
		major := 100 + r.IntN(41)
		if strings.Contains(f, "Version/") {
			major = 13 + r.IntN(6)
		}
		a := fmt.Sprintf(f, major, r.IntN(10000), r.IntN(1000))
		if _, ok := seen[a]; !ok {
			seen[a] = struct{}{}
			agents = append(agents, a)
		}
	}
	return agents
}

// loadRequests returns 16,384 requests, the same at every run, which the
// load generator sends in turn. The clients: 4% have an address of the set
// blocked, 2% one of the office, and the others one of the networks of the
// geo database, in sample, of both families. The requests: pages, static
// files, the API, a form, the status page, the admin pages, a method that the
// policy refuses, a deletion and a host that no rule allows. The headers:
// 2,000 browsers, which the cache of the analysis holds, some crawlers,
// programs and scanners, and, for 3% of the requests of browsers, a header
// that no other request has, which the cache never holds.
func loadRequests(sample []netip.Prefix, blocked []string) []loadRequest {
	r := rand.New(rand.NewPCG(2026, 61))
	var single []string
	for _, v := range blocked {
		if !strings.Contains(v, "/") && strings.Contains(v, ".") {
			single = append(single, v)
		}
	}
	const n = 1 << 14
	clients := mmdbtest.Addresses(sample, n, 7)
	browsers := loadAgents(2000)
	others := [][]string{
		{"Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)", "Mozilla/5.0 (compatible; bingbot/2.0; +http://www.bing.com/bingbot.htm)"},
		{"curl/8.17.0", "python-requests/2.32.5"},
		{"sqlmap/1.9.11#stable (https://sqlmap.org)", "Mozilla/5.00 (Nikto/2.5.0) (Evasions:None) (Test:007808)"},
	}
	requests := make([]loadRequest, n)
	for i := range requests {
		client := clients[i].String()
		switch x := r.IntN(100); {
		case x < 4:
			client = single[r.IntN(len(single))]
		case x < 6:
			client = fmt.Sprintf("203.0.113.%d", 1+r.IntN(254))
		}
		agent, unique := browsers[r.IntN(len(browsers))], r.IntN(100) < 3
		switch x := r.IntN(100); {
		case x >= 99:
			agent, unique = others[2][r.IntN(2)], false
		case x >= 97:
			agent, unique = others[1][r.IntN(2)], false
		case x >= 92:
			agent, unique = others[0][r.IntN(2)], false
		}
		req := loadRequest{Method: "GET", Host: "www.example.com", UniqueAgent: unique, Headers: map[string]string{
			"user-agent":      agent,
			"x-forwarded-for": client,
			"accept":          "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8",
			"accept-language": "en-US,en;q=0.9",
			"accept-encoding": "gzip, deflate, br",
		}}
		switch x := r.IntN(100); {
		case x < 40:
			req.Path = []string{"/", "/products/" + strconv.Itoa(r.IntN(5000)), "/search?q=item" + strconv.Itoa(r.IntN(100))}[r.IntN(3)]
		case x < 47:
			req.Method, req.Path = "HEAD", "/products/"+strconv.Itoa(r.IntN(5000))
		case x < 61:
			req.Path = fmt.Sprintf("/static/app-%d.js", r.IntN(200))
		case x < 77:
			req.Method, req.Host, req.Path = []string{"GET", "POST"}[r.IntN(2)], "api.example.com", fmt.Sprintf("/v1/orders/%d", r.IntN(100000))
			req.Headers["accept"] = "application/json"
		case x < 80:
			req.Method, req.Path = "POST", "/cart"
		case x < 83:
			req.Host, req.Path = "status.example.com", "/healthz"
		case x < 86:
			req.Path = fmt.Sprintf("/admin/users/%d", r.IntN(1000))
		case x < 87:
			req.Method, req.Path = "TRACE", "/"
		case x < 88:
			req.Method, req.Host, req.Path = "DELETE", "api.example.com", fmt.Sprintf("/v1/orders/%d", r.IntN(100000))
		case x < 90:
			req.Host, req.Path = "legacy.example.com", "/"
		default:
			req.Path = "/products/" + strconv.Itoa(r.IntN(5000))
		}
		requests[i] = req
	}
	return requests
}

// loadRun is one run of TestLoad: a new tessera of a profile, its memory
// sampler and a new Envoy.
type loadRun struct {
	e              *environment
	data           *loadData
	profile        loadProfile
	tools          string
	settings       loadSettings
	memoryLimit    string // GOMEMLIMIT, empty for none
	containerLimit int64  // the memory limit of the container, in MiB, 0 for none
	freshRefresh   bool   // the refresh renames files just modified, which tessera reads twice
	results        map[string]float64

	tessera, sampler, envoy string // containers
	admin, envoyAdmin       string // addresses on the host
	window                  int
}

// set records the measure name, unless it has no value, as a share of no
// requests.
func (l *loadRun) set(name string, value float64) {
	if !math.IsNaN(value) && !math.IsInf(value, 0) {
		l.results[name] = value
	}
}

// start starts tessera, with the configuration of the profile, and its
// memory sampler, and waits until tessera is ready.
func (l *loadRun) start(t *testing.T, name string) {
	t.Helper()
	config, err := filepath.Abs(filepath.Join("testdata", l.profile.config))
	if err != nil {
		t.Fatal(err)
	}
	args := []string{"--network-alias", "tessera", "--read-only",
		"--volume", config + ":/etc/tessera/config.yaml:ro", "--volume", l.data.volume + ":/etc/tessera/data:ro",
		"--publish", "127.0.0.1::9090"}
	if l.memoryLimit != "" {
		args = append(args, "--env", "GOMEMLIMIT="+l.memoryLimit)
	}
	if l.containerLimit > 0 {
		limit := fmt.Sprintf("%dm", l.containerLimit)
		args = append(args, "--memory", limit, "--memory-swap", limit)
	}
	tessera := l.e.runTail(t, name, append(args, l.e.tessera)...)
	l.tessera = tessera
	l.sampler = l.e.runTail(t, name+"-sampler", "--pid", "container:"+l.tessera, "--cgroupns", "host",
		"--volume", l.tools+":/load:ro", "--entrypoint", "/load/loadgen", l.e.tessera, "sample", "-interval", "50ms")
	// A kill makes the requests and the scrapes fail first: this says why,
	// before the container is removed.
	t.Cleanup(func() {
		if state, err := dockerOutput("inspect", "--format", "{{.State.OOMKilled}}", tessera); err == nil && state == "true" {
			t.Errorf("the kernel killed tessera for memory, under a limit of %d MiB", l.containerLimit)
		}
	})
	l.admin = hostAddress(t, l.tessera, "9090/tcp")
	poll(t, "http://"+l.admin+"/readyz", func(status int) bool { return status == http.StatusOK })
}

// startEnvoy starts Envoy, and waits until it reaches tessera.
func (l *loadRun) startEnvoy(t *testing.T) {
	t.Helper()
	config, err := filepath.Abs(filepath.Join("testdata", "envoy-load.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	l.envoy = l.e.run(t, "envoy-load", "--network-alias", "envoy", "--tmpfs", "/var/log/load:mode=1777",
		"--volume", config+":/etc/envoy/load.yaml:ro", "--publish", "127.0.0.1::8080", "--publish", "127.0.0.1::9901",
		l.e.envoy, "-c", "/etc/envoy/load.yaml", "--file-flush-interval-msec", "500")
	l.envoyAdmin = hostAddress(t, l.envoy, "9901/tcp")
	poll(t, "http://"+hostAddress(t, l.envoy, "8080/tcp")+"/", func(status int) bool { return status != http.StatusServiceUnavailable })
}

// atRest waits 12 seconds after tessera is ready, so that the first checks
// of every file have run, those of the sets every 10 seconds included, and
// records the memory of the last 5 seconds and its peak since the start
// under the prefix phase.
func (l *loadRun) atRest(t *testing.T, phase string) {
	t.Helper()
	time.Sleep(12 * time.Second)
	now := time.Now()
	samples := l.samples(t)
	l.memory(phase, samples, now.Add(-5*time.Second), now)
	if len(samples) > 0 {
		l.set(phase+"/memory: peak RSS since start MiB", mib(samples[len(samples)-1].PeakRSS))
		l.set(phase+"/memory: cgroup memory.peak MiB", mib(samples[len(samples)-1].Peak))
	}
	l.heap(phase, scrape(t, "http://"+l.admin+"/metrics"))
}

// measure runs the phases of a run of the representative configuration: a
// startup with files modified a minute before, which no check reads again;
// then a startup with files just modified, as the init container
// geoipupdate-first of the Kubernetes examples leaves them, which tessera
// reads again at its first check; then each rate; then the refresh.
func (l *loadRun) measure(t *testing.T) {
	l.data.stage(t, "first")
	l.data.swap(t, "first", false)
	l.data.touch(t, "1 minute ago")
	l.start(t, "tessera-settled")
	l.atRest(t, "startup, settled files")
	for _, container := range []string{l.sampler, l.tessera} {
		docker(t, "rm", "--force", container)
	}

	l.data.touch(t, "now")
	l.start(t, "tessera-load")
	l.startEnvoy(t)
	l.atRest(t, "startup, fresh files")
	l.dockerMemory(t, "startup, fresh files")

	for _, rate := range l.settings.rates {
		l.load(t, fmt.Sprintf("rate=%05.0f", rate), rate, l.settings.duration, nil)
	}
	l.data.stage(t, "second")
	// The refresh needs a window of at least 30 seconds: five before the
	// new files, the time to read them, and five after.
	l.load(t, fmt.Sprintf("refresh, rate=%05.0f", l.settings.refreshRate), l.settings.refreshRate, max(l.settings.duration, 30*time.Second), l.refresh)
	l.check(t)
}

// validate runs a startup with files just modified, then a refresh under
// load with files just modified, which tessera both reads twice, under the
// memory limit of the container, and checks that the kernel killed no
// process of tessera. The cgroup of a container is charged for the pages of
// a file that it reads first: here an earlier container read the binary, so
// the peak of the cgroup is also given with the pages of the binary, the
// resident memory of tessera that is not anonymous, as a node with one
// tessera charges them.
func (l *loadRun) validate(t *testing.T) {
	l.data.stage(t, "first")
	l.data.swap(t, "first", false)
	l.data.touch(t, "now")
	l.start(t, "tessera-limit")
	l.startEnvoy(t)
	l.atRest(t, "startup, fresh files")
	l.data.stage(t, "second")
	l.load(t, fmt.Sprintf("refresh, rate=%05.0f", l.settings.refreshRate), l.settings.refreshRate, max(l.settings.duration, 30*time.Second), l.refresh)
	l.check(t)

	samples := l.samples(t)
	var rss, cgroup, binary, anonKernel int64
	for _, s := range samples {
		rss, cgroup, anonKernel = max(rss, s.RSS), max(cgroup, s.Cgroup), max(anonKernel, s.Stat["anon"]+s.Stat["kernel"])
		binary = max(binary, s.Cgroup+max(0, s.RSS-s.Stat["anon"]-s.Stat["file_mapped"]))
	}
	limit := float64(l.containerLimit)
	l.set("limit/memory limit MiB", limit)
	l.set("limit/peak RSS MiB", mib(rss))
	l.set("limit/peak anon and kernel MiB", mib(anonKernel))
	l.set("limit/peak memory.current MiB", mib(cgroup))
	l.set("limit/peak memory.current with the binary MiB", mib(binary))
	l.set("limit/margin of the RSS %", 100*(1-mib(rss)/limit))
	l.set("limit/margin of memory.current with the binary %", 100*(1-mib(binary)/limit))
	l.set("limit/margin of anon and kernel %", 100*(1-mib(anonKernel)/limit))
}

// check fails when tessera reported a failed load or a recovered panic, or
// when the kernel killed a process of its container, and records the
// counters of memory.events of the cgroup.
func (l *loadRun) check(t *testing.T) {
	t.Helper()
	for _, event := range l.eventsSince(t, time.Time{}) {
		switch event["msg"] {
		case "database_load_failed", "set_load_failed", "panic_recovered":
			t.Errorf("tessera logged %v", event)
		}
	}
	samples := l.samples(t)
	if len(samples) == 0 {
		t.Fatal("no sample of the memory of tessera")
	}
	last := samples[len(samples)-1]
	for _, name := range []string{"high", "max", "oom", "oom_kill"} {
		l.set("memory.events: "+name, float64(last.Events[name]))
	}
	if n := last.Events["oom_kill"]; n != 0 {
		t.Errorf("the kernel killed %d processes in the container of tessera", n)
	}
	if state := docker(t, "inspect", "--format", "{{.State.Running}} {{.RestartCount}}", l.tessera); state != "true 0" {
		t.Errorf("tessera: running and restarts %q, want \"true 0\"", state)
	}
}

// load sends requests at rate through Envoy for the warmup and a window of
// duration, and records the measures of the window under the prefix phase.
// during, when not nil, runs at the start of the window, and returns when its
// measures are taken.
func (l *loadRun) load(t *testing.T, phase string, rate float64, duration time.Duration, during func(t *testing.T, phase string, begin, end time.Time)) {
	t.Helper()
	l.window++
	window := fmt.Sprintf("w%d", l.window)
	load := l.e.run(t, "load-"+window, "--volume", l.tools+":/load:ro", "--entrypoint", "/load/loadgen", l.e.tessera,
		"send", "-target", "http://envoy:8080", "-requests", "/load/requests.json", "-rate", fmt.Sprint(rate),
		"-warmup", l.settings.warmup.String(), "-duration", duration.String(), "-window", window)
	var started time.Time
	for deadline := time.Now().Add(time.Minute); started.IsZero(); {
		out, _ := dockerOutput("logs", load)
		if ns, ok := strings.CutPrefix(strings.SplitN(out, "\n", 2)[0], "started "); ok {
			n, err := strconv.ParseInt(ns, 10, 64)
			if err != nil {
				t.Fatal(err)
			}
			started = time.Unix(0, n)
		}
		if time.Now().After(deadline) {
			t.Fatalf("the load generator did not start: %q", out)
		}
		time.Sleep(100 * time.Millisecond)
	}
	begin := started.Add(l.settings.warmup)
	end := begin.Add(duration)
	const margin = 250 * time.Millisecond
	time.Sleep(time.Until(begin.Add(margin)))
	tesseraBefore, envoyBefore := scrape(t, "http://"+l.admin+"/metrics"), l.envoyStats(t)
	scraped := time.Now()
	if during != nil {
		during(t, phase, begin, end)
	} else {
		time.Sleep(time.Until(begin.Add(duration / 2)))
		l.dockerStats(t, phase, load)
	}
	time.Sleep(time.Until(end.Add(-margin)))
	tesseraAfter, envoyAfter := scrape(t, "http://"+l.admin+"/metrics"), l.envoyStats(t)
	seconds := time.Since(scraped).Seconds()

	if code := docker(t, "wait", load); code != "0" {
		t.Fatalf("the load generator exited with status %s", code)
	}
	out := docker(t, "logs", load)
	_, summary, _ := strings.Cut(out, "\n")
	var s struct {
		Rate          float64
		Requests      int
		Responses     map[string]int
		Errors        int
		LatencyMicros map[string]float64
		LateMicros    float64
	}
	if err := json.Unmarshal([]byte(summary), &s); err != nil {
		t.Fatalf("summary of the load generator: %v: %q", err, out)
	}
	t.Logf("%s: load generator: %s", phase, strings.TrimSpace(summary))
	l.set(phase+"/client: errors", float64(s.Errors))
	l.set(phase+"/client: p50 µs", s.LatencyMicros["p50"])
	l.set(phase+"/client: p99 µs", s.LatencyMicros["p99"])
	l.set(phase+"/client: p99.9 µs", s.LatencyMicros["p99.9"])
	l.set(phase+"/client: latest send µs", s.LateMicros)
	if n := s.Responses["503"] + s.Errors; n > 0 {
		t.Errorf("%s: %d requests without a decision of tessera (503 or no response)", phase, n)
	}

	// tessera: the decisions of the window and their time, its CPU, and
	// what it dropped.
	decisions := delta(tesseraBefore, tesseraAfter, "tessera_decisions_total", nil)
	denied := delta(tesseraBefore, tesseraAfter, "tessera_decisions_total", func(labels string) bool { return strings.Contains(labels, `action="deny"`) })
	l.set(phase+"/tessera: decisions per second", decisions/seconds)
	l.set(phase+"/tessera: share of denials %", 100*denied/decisions)
	for _, q := range []struct {
		name string
		q    float64
	}{{"p50", 0.5}, {"p90", 0.9}, {"p99", 0.99}, {"p99.9", 0.999}} {
		l.set(phase+"/tessera: decision "+q.name+" µs", 1e6*histogramQuantile(tesseraBefore, tesseraAfter, "tessera_decision_duration_seconds", q.q))
	}
	count := delta(tesseraBefore, tesseraAfter, "tessera_decision_duration_seconds_count", nil)
	for _, bucket := range []struct{ le, name string }{{"0.00025", "250 µs"}, {"0.001", "1 ms"}} {
		under := delta(tesseraBefore, tesseraAfter, "tessera_decision_duration_seconds_bucket", func(labels string) bool { return strings.Contains(labels, `le="`+bucket.le+`"`) })
		l.set(phase+"/tessera: decisions under "+bucket.name+" %", 100*under/count)
	}
	cpu := delta(tesseraBefore, tesseraAfter, "process_cpu_seconds_total", nil)
	l.set(phase+"/tessera: CPU cores", cpu/seconds)
	l.set(phase+"/tessera: CPU µs per decision", 1e6*cpu/decisions)
	hits := delta(tesseraBefore, tesseraAfter, "tessera_enrichment_user_agent_cache_lookups_total", func(labels string) bool { return strings.Contains(labels, `result="hit"`) })
	l.set(phase+"/tessera: user-agent cache hits %", 100*hits/delta(tesseraBefore, tesseraAfter, "tessera_enrichment_user_agent_cache_lookups_total", nil))
	for _, dropped := range []string{"tessera_decision_logs_dropped_total", "tessera_custom_metric_dropped_total"} {
		if n := delta(tesseraBefore, tesseraAfter, dropped, nil); n > 0 {
			l.set(phase+"/tessera: "+dropped, n)
		}
	}
	l.heap(phase, tesseraAfter)

	// Envoy: its statistic of the calls to tessera, in whole milliseconds,
	// and the time of each call of the window, in microseconds, from its
	// access log.
	under := delta(envoyBefore, envoyAfter, "envoy_cluster_upstream_rq_time_bucket", func(labels string) bool { return strings.Contains(labels, `le="0.5"`) })
	l.set(phase+"/envoy: calls under 1 ms %", 100*under/delta(envoyBefore, envoyAfter, "envoy_cluster_upstream_rq_time_count", nil))
	time.Sleep(time.Second) // the access log is written every 500 ms
	calls := l.accessLog(t, window)
	l.set(phase+"/envoy: calls", float64(len(calls)))
	for _, q := range []struct {
		name string
		q    float64
	}{{"p50", 0.5}, {"p90", 0.9}, {"p99", 0.99}, {"p99.9", 0.999}} {
		l.set(phase+"/envoy: call "+q.name+" µs", quantile(calls, q.q))
	}

	if during == nil {
		l.memory(phase, l.samples(t), begin, end)
	}
}

// updatedFiles returns the checks of the databases and of the sets of m whose
// result is updated.
func updatedFiles(m map[string]float64) float64 {
	updated := func(labels string) bool { return strings.Contains(labels, `result="updated"`) }
	return delta(nil, m, "tessera_enrichment_database_refreshes_total", updated) + delta(nil, m, "tessera_set_refreshes_total", updated)
}

// refresh renames the second version of the files, which load staged, over
// the files in use, five seconds into the window. It reads the heap every
// 250 ms until tessera has replaced the files of the profile, then for five
// more seconds, and records, until the end of the window, the peak of the
// memory and its parts at the peak of the cgroup.
func (l *loadRun) refresh(t *testing.T, phase string, begin, end time.Time) {
	t.Helper()
	time.Sleep(time.Until(begin.Add(5 * time.Second)))
	before := l.samples(t)
	if len(before) > 0 {
		l.set(phase+"/memory: peak RSS since start, before the refresh MiB", mib(before[len(before)-1].PeakRSS))
	}
	baseline := updatedFiles(scrape(t, "http://"+l.admin+"/metrics"))
	renamed := time.Now()
	l.data.swap(t, "second", l.freshRefresh)
	var heapPeak, rssPeak float64
	read := func() float64 {
		m := scrape(t, "http://"+l.admin+"/metrics")
		heapPeak = max(heapPeak, m["go_memstats_heap_inuse_bytes"])
		rssPeak = max(rssPeak, m["process_resident_memory_bytes"])
		return updatedFiles(m) - baseline
	}
	for deadline := time.Now().Add(30 * time.Second); read() < float64(l.profile.refreshed); time.Sleep(250 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("tessera did not replace the %d files of the second version within 30 seconds", l.profile.refreshed)
		}
	}
	l.set(phase+"/refresh: seconds to replace the files", time.Since(renamed).Seconds())
	// Five more seconds of the heap, while the old copies are collected.
	for stop := time.Now().Add(5 * time.Second); time.Now().Before(stop); time.Sleep(250 * time.Millisecond) {
		read()
	}
	l.set(phase+"/memory: peak Go heap in use MiB (scraped)", heapPeak/mebibyte)
	l.set(phase+"/memory: peak RSS MiB (scraped)", rssPeak/mebibyte)
	for _, event := range l.eventsSince(t, renamed.Add(-time.Second)) {
		switch {
		case event["msg"] == "database_loaded" && event["build_time"] == l.data.secondDB:
			l.set(phase+"/refresh: load ms of "+event["database"].(string), event["duration_ms"].(float64))
		case event["msg"] == "set_loaded":
			l.set(phase+"/refresh: load ms of "+event["set"].(string), event["duration_ms"].(float64))
		}
	}
	time.Sleep(time.Until(end))
	samples := l.samples(t)
	l.memory(phase, samples, renamed.Add(-time.Second), end)
	if len(samples) > 0 {
		l.set(phase+"/memory: peak RSS since start MiB", mib(samples[len(samples)-1].PeakRSS))
		l.set(phase+"/memory: cgroup memory.peak MiB", mib(samples[len(samples)-1].Peak))
	}
}

// eventsSince returns the events that tessera logged since a moment, all of
// them when since is zero, other than the decision events, which make the
// log long.
func (l *loadRun) eventsSince(t *testing.T, since time.Time) []map[string]any {
	t.Helper()
	args := []string{"logs", l.tessera}
	if !since.IsZero() {
		args = []string{"logs", "--since", strconv.FormatInt(since.Unix(), 10), l.tessera}
	}
	out, err := exec.Command("docker", args...).Output()
	if err != nil {
		t.Fatal(err)
	}
	var found []map[string]any
	for line := range strings.Lines(string(out)) {
		var event map[string]any
		if !strings.Contains(line, `"msg":"decision"`) && json.Unmarshal([]byte(line), &event) == nil {
			found = append(found, event)
		}
	}
	return found
}

// sample is a line of the memory sampler.
type sample struct {
	Time    int64            `json:"t"`
	RSS     int64            `json:"rss"`
	PeakRSS int64            `json:"hwm"`
	Cgroup  int64            `json:"cgroup"`
	Peak    int64            `json:"cgroup_peak"`
	Stat    map[string]int64 `json:"stat"`
	Events  map[string]int64 `json:"events"`
}

// samples returns the lines of the memory sampler so far.
func (l *loadRun) samples(t *testing.T) []sample {
	t.Helper()
	out, err := exec.Command("docker", "logs", l.sampler).Output()
	if err != nil {
		t.Fatal(err)
	}
	var samples []sample
	for line := range strings.Lines(string(out)) {
		var s sample
		if err := json.Unmarshal([]byte(line), &s); err != nil {
			t.Fatalf("memory sampler: %v: %q", err, line)
		}
		samples = append(samples, s)
	}
	return samples
}

func mib(bytes int64) float64 { return float64(bytes) / mebibyte }

// memory records, for the samples between begin and end, the median and the
// largest RSS, anonymous memory, memory of the cgroup, and working set, the
// memory of the cgroup less its inactive page cache, as Kubernetes and
// docker stats count it; and the parts of the memory of the cgroup at its
// largest.
func (l *loadRun) memory(phase string, samples []sample, begin, end time.Time) {
	var rss, anon, cgroup, working []float64
	var top sample
	for _, s := range samples {
		if s.Time >= begin.UnixNano() && s.Time < end.UnixNano() {
			rss = append(rss, mib(s.RSS))
			anon = append(anon, mib(s.Stat["anon"]))
			cgroup = append(cgroup, mib(s.Cgroup))
			working = append(working, mib(s.Cgroup-s.Stat["inactive_file"]))
			if s.Cgroup > top.Cgroup {
				top = s
			}
		}
	}
	for _, m := range []struct {
		name   string
		values []float64
	}{{"RSS", rss}, {"anon", anon}, {"cgroup memory.current", cgroup}, {"working set", working}} {
		if len(m.values) == 0 {
			continue
		}
		slices.Sort(m.values)
		l.set(phase+"/memory: median "+m.name+" MiB", median(m.values))
		l.set(phase+"/memory: max "+m.name+" MiB", m.values[len(m.values)-1])
	}
	if top.Cgroup > 0 {
		l.set(phase+"/memory at the cgroup peak: RSS MiB", mib(top.RSS))
		for _, field := range []string{"anon", "anon_thp", "active_anon", "inactive_anon", "file", "active_file", "inactive_file", "file_mapped", "kernel", "kernel_stack", "pagetables", "slab", "sock"} {
			l.set(phase+"/memory at the cgroup peak: "+field+" MiB", mib(top.Stat[field]))
		}
	}
}

// heap records the Go heap and the RSS that tessera reports in m.
func (l *loadRun) heap(phase string, m map[string]float64) {
	for _, name := range []string{"go_memstats_heap_inuse_bytes", "go_memstats_heap_alloc_bytes", "go_memstats_sys_bytes", "go_memstats_next_gc_bytes", "process_resident_memory_bytes"} {
		if v, ok := m[name]; ok {
			l.set(phase+"/metrics: "+name+" MiB", v/mebibyte)
		}
	}
}

// dockerMemory records the memory that docker stats reports for tessera.
func (l *loadRun) dockerMemory(t *testing.T, phase string) {
	t.Helper()
	stats := dockerStats(t, l.tessera)
	l.set(phase+"/docker stats: tessera memory MiB", stats[l.tessera].memory)
}

// dockerStats records the CPU of each container and the memory of tessera
// that docker stats reports.
func (l *loadRun) dockerStats(t *testing.T, phase, load string) {
	t.Helper()
	upstream := "upstream-" + l.e.suffix
	stats := dockerStats(t, l.tessera, l.envoy, upstream, load)
	l.set(phase+"/docker stats: tessera memory MiB", stats[l.tessera].memory)
	for name, container := range map[string]string{"tessera": l.tessera, "envoy": l.envoy, "upstream": upstream, "load generator": load} {
		l.set(phase+"/docker stats: CPU % of "+name, stats[container].cpu)
	}
}

type containerStats struct{ cpu, memory float64 }

// dockerStats returns the CPU, in percent of one CPU, and the memory, in
// MiB, that docker stats reports for each container.
func dockerStats(t *testing.T, containers ...string) map[string]containerStats {
	t.Helper()
	out := docker(t, append([]string{"stats", "--no-stream", "--format", "{{.Name}}\t{{.CPUPerc}}\t{{.MemUsage}}"}, containers...)...)
	stats := map[string]containerStats{}
	for line := range strings.Lines(out) {
		fields := strings.Split(strings.TrimSpace(line), "\t")
		if len(fields) != 3 {
			t.Fatalf("docker stats: %q", line)
		}
		cpu, err := strconv.ParseFloat(strings.TrimSuffix(fields[1], "%"), 64)
		if err != nil {
			t.Fatalf("docker stats: %q", line)
		}
		usage, _, _ := strings.Cut(fields[2], " / ")
		stats[fields[0]] = containerStats{cpu: cpu, memory: parseSize(t, usage)}
	}
	return stats
}

// parseSize returns the size that docker stats writes, such as 123.4MiB, in
// MiB.
func parseSize(t *testing.T, s string) float64 {
	t.Helper()
	for _, unit := range []struct {
		suffix string
		mib    float64
	}{{"GiB", 1024}, {"MiB", 1}, {"KiB", 1.0 / 1024}, {"B", 1.0 / (1 << 20)}} {
		if number, ok := strings.CutSuffix(s, unit.suffix); ok {
			v, err := strconv.ParseFloat(number, 64)
			if err != nil {
				t.Fatalf("docker stats: size %q", s)
			}
			return v * unit.mib
		}
	}
	t.Fatalf("docker stats: size %q", s)
	return 0
}

// envoyStats returns Envoy's statistic of the time of the calls to tessera.
func (l *loadRun) envoyStats(t *testing.T) map[string]float64 {
	t.Helper()
	return scrape(t, "http://"+l.envoyAdmin+"/stats/prometheus?filter="+url.QueryEscape(`^cluster\.tessera\.upstream_rq_time$`))
}

// accessLog returns the times, in microseconds, of the calls to tessera of
// the requests of window, sorted, from Envoy's access log.
func (l *loadRun) accessLog(t *testing.T, window string) []float64 {
	t.Helper()
	cmd := exec.Command("docker", "exec", l.envoy, "cat", "/var/log/load/access.log")
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var calls []float64
	sc := bufio.NewScanner(out)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) != 3 || fields[0] != window {
			continue
		}
		if us, err := strconv.ParseFloat(fields[1], 64); err == nil {
			calls = append(calls, us)
		}
	}
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	slices.Sort(calls)
	return calls
}

// quantile returns the q-quantile of the sorted values.
func quantile(sorted []float64, q float64) float64 {
	if len(sorted) == 0 {
		return math.NaN()
	}
	i := int(math.Ceil(q*float64(len(sorted)))) - 1
	return sorted[min(max(i, 0), len(sorted)-1)]
}

// scrape returns the samples of the Prometheus text format at url, by series:
// the name with its labels, as written.
func scrape(t *testing.T, url string) map[string]float64 {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]float64{}
	for line := range strings.Lines(string(body)) {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		i := strings.LastIndexByte(line, ' ')
		v, err := strconv.ParseFloat(line[i+1:], 64)
		if err != nil {
			t.Fatalf("%s: %q", url, line)
		}
		m[line[:i]] = v
	}
	return m
}

// delta returns the growth from before to after of the series of the metric
// name whose labels match, all of them when match is nil.
func delta(before, after map[string]float64, name string, match func(labels string) bool) float64 {
	var sum float64
	for series, v := range after {
		metric, labels, _ := strings.Cut(series, "{")
		if metric == name && (match == nil || match(labels)) {
			sum += v - before[series]
		}
	}
	return sum
}

// histogramQuantile returns the q-quantile of the observations of the
// histogram name from before to after, all its labels together, by linear
// interpolation in the bucket that holds it, as histogram_quantile does in
// PromQL.
func histogramQuantile(before, after map[string]float64, name string, q float64) float64 {
	counts := map[float64]float64{}
	for series, v := range after {
		metric, labels, _ := strings.Cut(series, "{")
		if metric != name+"_bucket" {
			continue
		}
		_, le, _ := strings.Cut(labels, `le="`)
		le, _, _ = strings.Cut(le, `"`)
		bound, err := strconv.ParseFloat(le, 64)
		if err != nil {
			continue
		}
		counts[bound] += v - before[series]
	}
	var bounds []float64
	for b := range counts {
		bounds = append(bounds, b)
	}
	slices.Sort(bounds)
	total := counts[math.Inf(1)]
	if total == 0 {
		return math.NaN()
	}
	rank := q * total
	lower, below := 0.0, 0.0
	for _, b := range bounds {
		if counts[b] >= rank {
			if math.IsInf(b, 1) {
				return lower
			}
			return lower + (b-lower)*(rank-below)/(counts[b]-below)
		}
		lower, below = b, counts[b]
	}
	return math.NaN()
}
