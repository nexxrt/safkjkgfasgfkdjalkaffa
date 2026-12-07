package api

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReadHostRAMMetricsProcMeminfoAndCgroupFallback(t *testing.T) {
	dir := t.TempDir()
	meminfo := filepath.Join(dir, "meminfo")
	cgCur := filepath.Join(dir, "memory.current")
	cgMax := filepath.Join(dir, "memory.max")

	// 4 GiB host RAM, 1.5 GiB available -> 2.5 GiB used (62.5%)
	if err := os.WriteFile(meminfo, []byte(
		"MemTotal:        4194304 kB\n"+
			"MemFree:          524288 kB\n"+
			"MemAvailable:    1572864 kB\n"+
			"Buffers:          131072 kB\n"+
			"Cached:           917504 kB\n",
	), 0o600); err != nil {
		t.Fatalf("write meminfo: %v", err)
	}
	// Cgroup unlimited ("max") -> must fall back to /proc/meminfo!
	if err := os.WriteFile(cgCur, []byte("536870912\n"), 0o600); err != nil {
		t.Fatalf("write cg cur: %v", err)
	}
	if err := os.WriteFile(cgMax, []byte("max\n"), 0o600); err != nil {
		t.Fatalf("write cg max: %v", err)
	}

	got := readHostRAMMetricsFromPaths(cgCur, cgMax, meminfo)
	if !got.Available {
		t.Fatalf("expected ram metrics available from meminfo")
	}
	if got.TotalMB != 4096 || got.UsedMB != 2560 || got.Percent != 62.5 {
		t.Fatalf("unexpected meminfo metrics: %+v", got)
	}

	// Explicit 2 GiB cgroup limit (< 4 GiB host) -> prefer container cgroup metrics (512 / 2048 MB = 25.0%)
	if err := os.WriteFile(cgMax, []byte("2147483648\n"), 0o600); err != nil {
		t.Fatalf("write finite cg max: %v", err)
	}
	gotCG := readHostRAMMetricsFromPaths(cgCur, cgMax, meminfo)
	if !gotCG.Available || gotCG.TotalMB != 2048 || gotCG.UsedMB != 512 || gotCG.Percent != 25 {
		t.Fatalf("unexpected cgroup metrics: %+v", gotCG)
	}

	// Legacy meminfo without MemAvailable -> uses MemFree + Buffers + Cached
	legacyMem := filepath.Join(dir, "legacy_meminfo")
	if err := os.WriteFile(legacyMem, []byte(
		"MemTotal:        2097152 kB\n"+
			"MemFree:          524288 kB\n"+
			"Buffers:          262144 kB\n"+
			"Cached:           262144 kB\n",
	), 0o600); err != nil {
		t.Fatalf("write legacy meminfo: %v", err)
	}
	gotLegacy := readHostRAMMetricsFromPaths(filepath.Join(dir, "missing"), filepath.Join(dir, "missing2"), legacyMem)
	if !gotLegacy.Available || gotLegacy.TotalMB != 2048 || gotLegacy.UsedMB != 1024 || gotLegacy.Percent != 50 {
		t.Fatalf("unexpected legacy meminfo metrics: %+v", gotLegacy)
	}

	// Missing files -> cleanly Available=false
	gotMissing := readHostRAMMetricsFromPaths(filepath.Join(dir, "nope1"), filepath.Join(dir, "nope2"), filepath.Join(dir, "nope3"))
	if gotMissing.Available {
		t.Fatalf("expected Available=false when files missing, got %+v", gotMissing)
	}
}
