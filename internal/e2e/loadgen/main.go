// Command loadgen is the load generator and the memory sampler of the load
// measurement, make bench-load. The test of internal/e2e builds it for Linux
// and runs it in containers next to Envoy and tessera; it is not part of the
// tessera binary.
//
// Usage:
//
//	loadgen send -target http://envoy:8080 -requests requests.json -rate 5000 -warmup 10s -duration 30s -window r1
//	loadgen sample -interval 50ms
//
// send sends the requests of a JSON file in turn, at a constant rate, from
// as many connections as it needs up to -connections, whatever the time of
// the responses: each request has the time at which it is due, and its
// latency counts from that time, so that a slow response delays no later
// request. It hands the requests due to its connections every millisecond, so
// a latency carries up to 1 ms of its own queueing. The requests due during
// -duration, after -warmup, carry the header x-load-window with the value of
// -window. A request marked unique_agent gets a user-agent header that no
// other request has, the header of the file followed by -window and its
// number. It prints the line "started <unix nanoseconds>" when the first
// request is due, then a JSON summary of the requests of the window. When
// requests of the file have a class, the summary adds the requests and the
// latency of each class.
//
// sample prints, every -interval, a JSON line with the memory of process 1
// of its PID namespace, from /proc, and of its cgroup, from /sys/fs/cgroup:
// memory.current, memory.peak, fields of memory.stat and memory.events.
// It stops when it is stopped or the process ends. Run it with --pid
// container:<name> and --cgroupns host.
package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: loadgen send|sample [flags]")
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "send":
		err = send(os.Args[2:])
	case "sample":
		err = sample(os.Args[2:])
	default:
		err = fmt.Errorf("unknown command %q", os.Args[1])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "loadgen:", err)
		os.Exit(1)
	}
}

// Request is a request of the file of send.
type Request struct {
	Method  string            `json:"method"`
	Host    string            `json:"host"`
	Path    string            `json:"path"`
	Headers map[string]string `json:"headers"`
	// UniqueAgent gives the request a user-agent header of its own.
	UniqueAgent bool `json:"unique_agent,omitempty"`
	// Class, when set, is the class of the request, whose latency the
	// summary reports apart too.
	Class string `json:"class,omitempty"`
}

// Summary is what send prints about the requests of the window.
type Summary struct {
	// Rate is the rate asked for, in requests per second.
	Rate float64
	// Requests were due in the window; Responses got one, by status code;
	// Errors got none.
	Requests  int
	Responses map[int]int
	Errors    int
	// LatencyMicros are percentiles of the time from when each request was
	// due to the end of its response, in microseconds: p50, p90, p99,
	// p99.9 and the maximum.
	LatencyMicros map[string]float64
	// LateMicros is the largest delay between when a request was due and
	// when it was sent.
	LateMicros float64
	// Classes are the requests of the window by class, absent when no
	// request of the file has a class. A request without a class is in
	// none.
	Classes map[string]Class `json:",omitempty"`
}

// Class is what send prints about the requests of a class in the window.
type Class struct {
	// Requests were due in the window.
	Requests int
	// LatencyMicros are the p50, p99 and p99.9 of the latency of those
	// that got a response, in microseconds, as in Summary; absent when
	// none got one.
	LatencyMicros map[string]float64 `json:",omitempty"`
}

// job is a request to send, its index in the file and when it is due.
type job struct {
	index int
	due   time.Time
}

// result is the outcome of a request of the window.
type result struct {
	status  int // 0 for an error
	latency time.Duration
	late    time.Duration
	class   string
}

func send(args []string) error {
	fs := flag.NewFlagSet("send", flag.ContinueOnError)
	target := fs.String("target", "http://envoy:8080", "the base URL of Envoy")
	file := fs.String("requests", "requests.json", "the JSON file of the requests")
	rate := fs.Float64("rate", 1000, "requests per second")
	warmup := fs.Duration("warmup", 10*time.Second, "the time before the window")
	duration := fs.Duration("duration", 30*time.Second, "the time of the window")
	window := fs.String("window", "window", "the value of the header x-load-window in the window")
	connections := fs.Int("connections", 256, "the largest number of connections")
	if err := fs.Parse(args); err != nil {
		return err
	}
	data, err := os.ReadFile(*file)
	if err != nil {
		return err
	}
	var requests []Request
	if err := json.Unmarshal(data, &requests); err != nil {
		return err
	}
	if len(requests) == 0 || *rate <= 0 {
		return errors.New("no request to send")
	}
	for i, r := range requests {
		if _, err := http.NewRequest(r.Method, *target+r.Path, nil); err != nil {
			return fmt.Errorf("request %d: %w", i, err)
		}
	}

	client := &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			MaxIdleConns:        *connections,
			MaxIdleConnsPerHost: *connections,
			MaxConnsPerHost:     *connections,
			IdleConnTimeout:     time.Minute,
			DisableCompression:  true,
		},
	}
	start := time.Now().Add(100 * time.Millisecond)
	begin, end := start.Add(*warmup), start.Add(*warmup+*duration)
	total := int((*warmup + *duration).Seconds() * *rate)
	interval := time.Duration(float64(time.Second) / *rate)

	jobs := make(chan job, *connections)
	results := make(chan []result, *connections)
	var workers sync.WaitGroup
	for range *connections {
		workers.Go(func() {
			var mine []result
			for j := range jobs {
				inWindow := !j.due.Before(begin) && j.due.Before(end)
				r := requests[j.index%len(requests)]
				req, _ := http.NewRequest(r.Method, *target+r.Path, nil)
				req.Host = r.Host
				for name, value := range r.Headers {
					req.Header.Set(name, value)
				}
				if r.UniqueAgent {
					req.Header.Set("user-agent", fmt.Sprintf("%s id/%s-%d", r.Headers["user-agent"], *window, j.index))
				}
				if inWindow {
					req.Header.Set("x-load-window", *window)
				}
				sent := time.Now()
				status := 0
				if resp, err := client.Do(req); err == nil {
					_, _ = io.Copy(io.Discard, resp.Body)
					_ = resp.Body.Close()
					status = resp.StatusCode
				}
				if inWindow {
					mine = append(mine, result{status: status, latency: time.Since(j.due), late: sent.Sub(j.due), class: r.Class})
				}
			}
			results <- mine
		})
	}

	time.Sleep(time.Until(start))
	fmt.Printf("started %d\n", start.UnixNano())
	for next := 0; next < total; {
		due := min(int(time.Since(start)/interval)+1, total)
		for ; next < due; next++ {
			jobs <- job{index: next, due: start.Add(time.Duration(next) * interval)}
		}
		time.Sleep(time.Millisecond)
	}
	close(jobs)
	workers.Wait()
	close(results)

	var all [][]result
	for rs := range results {
		all = append(all, rs)
	}
	return json.NewEncoder(os.Stdout).Encode(summarize(*rate, all))
}

// summarize returns the summary of the results of the window, sent at rate.
func summarize(rate float64, window [][]result) Summary {
	s := Summary{Rate: rate, Responses: map[int]int{}}
	var latencies []time.Duration
	classes := map[string]int{}
	byClass := map[string][]time.Duration{}
	for _, rs := range window {
		for _, r := range rs {
			s.Requests++
			if r.class != "" {
				classes[r.class]++
			}
			if r.status == 0 {
				s.Errors++
				continue
			}
			s.Responses[r.status]++
			latencies = append(latencies, r.latency)
			if r.class != "" {
				byClass[r.class] = append(byClass[r.class], r.latency)
			}
			s.LateMicros = max(s.LateMicros, float64(r.late.Microseconds()))
		}
	}
	slices.Sort(latencies)
	s.LatencyMicros = map[string]float64{}
	for name, q := range map[string]float64{"p50": 0.5, "p90": 0.9, "p99": 0.99, "p99.9": 0.999, "max": 1} {
		s.LatencyMicros[name] = float64(Quantile(latencies, q).Microseconds())
	}
	for class, n := range classes {
		if s.Classes == nil {
			s.Classes = map[string]Class{}
		}
		c := Class{Requests: n}
		if l := byClass[class]; len(l) > 0 {
			slices.Sort(l)
			c.LatencyMicros = map[string]float64{}
			for name, q := range map[string]float64{"p50": 0.5, "p99": 0.99, "p99.9": 0.999} {
				c.LatencyMicros[name] = float64(Quantile(l, q).Microseconds())
			}
		}
		s.Classes[class] = c
	}
	return s
}

// Quantile returns the q-quantile of the sorted durations d, the smallest
// value with at least a share q of the values at or below it, or 0 when d is
// empty.
func Quantile(d []time.Duration, q float64) time.Duration {
	if len(d) == 0 {
		return 0
	}
	i := int(q*float64(len(d))+0.999999) - 1
	return d[min(max(i, 0), len(d)-1)]
}

// Sample is a line of sample: the time, in Unix nanoseconds; the resident
// set size of the process and its peak, from VmRSS and VmHWM; the
// memory.current and memory.peak of its cgroup, the fields of its
// memory.stat named in statFields and the counters of its memory.events, in
// bytes and counts.
type Sample struct {
	Time    int64            `json:"t"`
	RSS     int64            `json:"rss"`
	PeakRSS int64            `json:"hwm"`
	Cgroup  int64            `json:"cgroup"`
	Peak    int64            `json:"cgroup_peak"`
	Stat    map[string]int64 `json:"stat"`
	Events  map[string]int64 `json:"events"`
}

// statFields are the fields of memory.stat that sample reports: the mapped
// anonymous memory, its transparent huge pages, and the anonymous memory on
// the lists of the kernel, which also holds the parts of huge pages that the
// process no longer maps; the page cache and the mapped files, such as the
// binary; and the memory of the kernel.
var statFields = []string{"anon", "anon_thp", "active_anon", "inactive_anon", "file", "active_file", "inactive_file", "file_mapped", "shmem", "kernel", "kernel_stack", "pagetables", "slab", "sock"}

func sample(args []string) error {
	fs := flag.NewFlagSet("sample", flag.ContinueOnError)
	interval := fs.Duration("interval", 50*time.Millisecond, "the time between two samples")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cgroup, err := os.ReadFile("/proc/1/cgroup")
	if err != nil {
		return err
	}
	path, ok := strings.CutPrefix(strings.TrimSpace(string(cgroup)), "0::")
	if !ok {
		return fmt.Errorf("/proc/1/cgroup: %q is not a cgroup v2 path", cgroup)
	}
	dir := "/sys/fs/cgroup" + path
	number := func(name string) (int64, error) {
		data, err := os.ReadFile(dir + "/" + name)
		if err != nil {
			return 0, err
		}
		return strconv.ParseInt(strings.TrimSpace(string(data)), 10, 64)
	}
	out := json.NewEncoder(os.Stdout)
	for tick := time.Tick(*interval); ; <-tick {
		s := Sample{Time: time.Now().UnixNano(), Stat: map[string]int64{}, Events: map[string]int64{}}
		status, err := os.ReadFile("/proc/1/status")
		if err != nil {
			return nil // the process has ended
		}
		s.RSS, s.PeakRSS = ProcStatus(status, "VmRSS:"), ProcStatus(status, "VmHWM:")
		if s.Cgroup, err = number("memory.current"); err != nil {
			return err
		}
		if s.Peak, err = number("memory.peak"); err != nil {
			return err
		}
		stat, err := os.ReadFile(dir + "/memory.stat")
		if err != nil {
			return err
		}
		for _, field := range statFields {
			s.Stat[field] = MemoryStat(stat, field)
		}
		events, err := os.ReadFile(dir + "/memory.events")
		if err != nil {
			return err
		}
		for _, field := range []string{"low", "high", "max", "oom", "oom_kill"} {
			s.Events[field] = MemoryStat(events, field)
		}
		if err := out.Encode(s); err != nil {
			return err
		}
	}
}

// ProcStatus returns the value of the field of /proc/<pid>/status in bytes,
// such as "VmRSS:", which the file gives in kB, or -1 when it has none.
func ProcStatus(status []byte, field string) int64 {
	sc := bufio.NewScanner(strings.NewReader(string(status)))
	for sc.Scan() {
		if rest, ok := strings.CutPrefix(sc.Text(), field); ok {
			if kb, err := strconv.ParseInt(strings.TrimSuffix(strings.TrimSpace(rest), " kB"), 10, 64); err == nil {
				return kb * 1024
			}
		}
	}
	return -1
}

// MemoryStat returns the value of key in the content of a memory.stat or
// memory.events file of cgroup v2, or -1 when it has none.
func MemoryStat(stat []byte, key string) int64 {
	sc := bufio.NewScanner(strings.NewReader(string(stat)))
	for sc.Scan() {
		if name, value, ok := strings.Cut(sc.Text(), " "); ok && name == key {
			if n, err := strconv.ParseInt(value, 10, 64); err == nil {
				return n
			}
		}
	}
	return -1
}
