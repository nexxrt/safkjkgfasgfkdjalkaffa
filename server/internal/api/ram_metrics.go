package api

import (
	"bufio"
	"math"
	"os"
	"strconv"
	"strings"
)

type hostRAMMetrics struct {
	Available bool
	UsedMB    float64
	TotalMB   float64
	Percent   float64
}

func round1(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return math.Round(v*10) / 10
}

// readHostRAMMetrics reads real container (cgroup v2) or Linux host (/proc/meminfo) memory usage.
// Returns Available=false cleanly on non-Linux hosts where procfs/cgroupfs are unavailable.
func readHostRAMMetrics() hostRAMMetrics {
	return readHostRAMMetricsFromPaths("/sys/fs/cgroup/memory.current", "/sys/fs/cgroup/memory.max", "/proc/meminfo")
}

func readHostRAMMetricsFromPaths(cgroupCurPath, cgroupMaxPath, meminfoPath string) hostRAMMetrics {
	procMem := parseProcMeminfo(meminfoPath)
	cgMem := parseCgroupV2Memory(cgroupCurPath, cgroupMaxPath)

	// Prefer cgroup limit only when an explicit container memory cap smaller than host RAM is configured.
	if cgMem.Available && (!procMem.Available || cgMem.TotalMB <= procMem.TotalMB) {
		return cgMem
	}
	if procMem.Available {
		return procMem
	}
	return hostRAMMetrics{}
}

func parseCgroupV2Memory(curPath, maxPath string) hostRAMMetrics {
	curRaw, err := os.ReadFile(curPath)
	if err != nil {
		return hostRAMMetrics{}
	}
	maxRaw, err := os.ReadFile(maxPath)
	if err != nil {
		return hostRAMMetrics{}
	}
	maxStr := strings.TrimSpace(string(maxRaw))
	if maxStr == "" || maxStr == "max" {
		return hostRAMMetrics{}
	}
	curBytes, err1 := strconv.ParseUint(strings.TrimSpace(string(curRaw)), 10, 64)
	maxBytes, err2 := strconv.ParseUint(maxStr, 10, 64)
	if err1 != nil || err2 != nil || maxBytes == 0 {
		return hostRAMMetrics{}
	}
	if curBytes > maxBytes {
		curBytes = maxBytes
	}
	usedMB := float64(curBytes) / (1024 * 1024)
	totalMB := float64(maxBytes) / (1024 * 1024)
	pct := (float64(curBytes) / float64(maxBytes)) * 100
	return hostRAMMetrics{
		Available: true,
		UsedMB:    round1(usedMB),
		TotalMB:   round1(totalMB),
		Percent:   round1(pct),
	}
}

func parseProcMeminfo(path string) hostRAMMetrics {
	f, err := os.Open(path)
	if err != nil {
		return hostRAMMetrics{}
	}
	defer func() { _ = f.Close() }()

	var memTotalKB, memAvailKB, memFreeKB, buffersKB, cachedKB uint64
	hasAvail := false
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		val, err := strconv.ParseUint(fields[1], 10, 64)
		if err != nil {
			continue
		}
		switch fields[0] {
		case "MemTotal:":
			memTotalKB = val
		case "MemAvailable:":
			memAvailKB = val
			hasAvail = true
		case "MemFree:":
			memFreeKB = val
		case "Buffers:":
			buffersKB = val
		case "Cached:":
			cachedKB = val
		}
	}
	if memTotalKB == 0 {
		return hostRAMMetrics{}
	}
	availKB := memAvailKB
	if !hasAvail {
		availKB = memFreeKB + buffersKB + cachedKB
	}
	if availKB > memTotalKB {
		availKB = memTotalKB
	}
	usedKB := memTotalKB - availKB
	usedMB := float64(usedKB) / 1024
	totalMB := float64(memTotalKB) / 1024
	pct := (float64(usedKB) / float64(memTotalKB)) * 100
	return hostRAMMetrics{
		Available: true,
		UsedMB:    round1(usedMB),
		TotalMB:   round1(totalMB),
		Percent:   round1(pct),
	}
}
