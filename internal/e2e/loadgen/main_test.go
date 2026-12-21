package main

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"
)

func TestProcStatus(t *testing.T) {
	status := []byte("Name:\ttessera\nVmHWM:\t  360448 kB\nVmRSS:\t  243712 kB\nThreads:\t14\n")
	if got := ProcStatus(status, "VmRSS:"); got != 243712*1024 {
		t.Errorf("VmRSS: %d", got)
	}
	if got := ProcStatus(status, "VmHWM:"); got != 360448*1024 {
		t.Errorf("VmHWM: %d", got)
	}
	if got := ProcStatus(status, "VmSwap:"); got != -1 {
		t.Errorf("VmSwap: %d, want -1", got)
	}
}

func TestMemoryStat(t *testing.T) {
	stat := []byte("anon 222822400\nfile 104857600\nkernel 1048576\nactive_file 52428800\ninactive_file 52428800\n")
	for key, want := range map[string]int64{"anon": 222822400, "file": 104857600, "inactive_file": 52428800, "shmem": -1} {
		if got := MemoryStat(stat, key); got != want {
			t.Errorf("%s: %d, want %d", key, got, want)
		}
	}
}

func TestQuantile(t *testing.T) {
	var d []time.Duration
	for i := 1; i <= 100; i++ {
		d = append(d, time.Duration(i))
	}
	for q, want := range map[float64]time.Duration{0.5: 50, 0.99: 99, 0.999: 100, 1: 100, 0: 1} {
		if got := Quantile(d, q); got != want {
			t.Errorf("Quantile(%v): %d, want %d", q, got, want)
		}
	}
	if got := Quantile(nil, 0.5); got != 0 {
		t.Errorf("Quantile of nothing: %d", got)
	}
}

func TestSummarize(t *testing.T) {
	µs := time.Microsecond
	// Without a class, the summary is the one that send has always printed.
	window := [][]result{
		{{status: 200, latency: 1000 * µs, late: 10 * µs}, {status: 403, latency: 2000 * µs}},
		{{status: 0, latency: 9000 * µs, late: 50 * µs}, {status: 200, latency: 3000 * µs, late: 5 * µs}},
	}
	out, err := json.Marshal(summarize(1000, window))
	if err != nil {
		t.Fatal(err)
	}
	want := `{"Rate":1000,"Requests":4,"Responses":{"200":2,"403":1},"Errors":1,"LatencyMicros":{"max":3000,"p50":2000,"p90":3000,"p99":3000,"p99.9":3000},"LateMicros":10}`
	if string(out) != want {
		t.Errorf("without classes:\n got %s\nwant %s", out, want)
	}

	// With classes, the summary adds each class, with its requests, errors
	// included, and the latency of its responses. A request without a
	// class counts in the whole window only.
	var classed [][]result
	for _, rs := range window {
		var mine []result
		for _, r := range rs {
			r.class = "page"
			mine = append(mine, r)
		}
		classed = append(classed, mine)
	}
	for i := 1; i <= 100; i++ {
		classed[0] = append(classed[0], result{status: 200, latency: time.Duration(i) * 100 * µs, class: "api"})
	}
	classed[1] = append(classed[1], result{status: 200, latency: 500 * µs})
	// A class whose requests all failed has no latency.
	classed[1] = append(classed[1], result{status: 0, latency: 7000 * µs, class: "failing"}, result{status: 0, class: "failing"})
	s := summarize(1000, classed)
	if s.Requests != 107 || s.Errors != 3 || s.Responses[200] != 103 {
		t.Errorf("whole window: requests %d, errors %d, responses 200 %d, want 107, 3 and 103", s.Requests, s.Errors, s.Responses[200])
	}
	wantClasses := map[string]Class{
		"page":    {Requests: 4, LatencyMicros: map[string]float64{"p50": 2000, "p99": 3000, "p99.9": 3000}},
		"api":     {Requests: 100, LatencyMicros: map[string]float64{"p50": 5000, "p99": 9900, "p99.9": 10000}},
		"failing": {Requests: 2},
	}
	if !reflect.DeepEqual(s.Classes, wantClasses) {
		t.Errorf("classes: %+v, want %+v", s.Classes, wantClasses)
	}
	out, err = json.Marshal(s.Classes["failing"])
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"Requests":2}`; string(out) != want {
		t.Errorf("class without a response: %s, want %s", out, want)
	}

	var requests []Request
	if err := json.Unmarshal([]byte(`[{"method":"GET","host":"www.example.com","path":"/","headers":{},"class":"page"},{"method":"GET","host":"www.example.com","path":"/","headers":{}}]`), &requests); err != nil {
		t.Fatal(err)
	}
	if requests[0].Class != "page" || requests[1].Class != "" {
		t.Errorf("classes of the file: %q and %q, want page and none", requests[0].Class, requests[1].Class)
	}
}
