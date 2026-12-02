package main

import (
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
