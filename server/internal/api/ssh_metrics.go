package api

import (
	"bufio"
	"io"
	"os"
	"strings"
	"sync"
	"time"
)

const (
	maxSSHLogScanBytes = 8 << 20 // Bounded read of last 8 MiB to keep latency & memory bounded.
	sshMetricsCacheTTL = 15 * time.Second
)

// SSHFailureMetrics reports failed SSH authentication attempts parsed from a read-only host auth log.
type SSHFailureMetrics struct {
	SinceBoot int64 `json:"ssh_failed_since_boot"`
	Total     int64 `json:"ssh_failed_total"`
	Available bool  `json:"ssh_log_available"`
}

type sshMetricsCache struct {
	mu        sync.Mutex
	fetchedAt time.Time
	cached    SSHFailureMetrics
}

// isFailedSSHLine matches standard OpenSSH authentication failure entries in auth.log / secure.
func isFailedSSHLine(line string) bool {
	if !strings.Contains(line, "sshd") {
		return false
	}
	return strings.Contains(line, "Failed password") ||
		strings.Contains(line, "Failed publickey") ||
		strings.Contains(line, "Invalid user") ||
		strings.Contains(line, "Connection closed by authenticating user") ||
		strings.Contains(line, "maximum authentication attempts exceeded")
}

// parseSyslogTimestamp parses either ISO-8601 (RFC3339) or BSD syslog timestamps ("Dec  6 03:10:00").
func parseSyslogTimestamp(line string, now time.Time) (time.Time, bool) {
	fields := strings.Fields(line)
	if len(fields) == 0 {
		return time.Time{}, false
	}
	if ts, err := time.Parse(time.RFC3339Nano, fields[0]); err == nil {
		return ts, true
	}
	if ts, err := time.Parse(time.RFC3339, fields[0]); err == nil {
		return ts, true
	}
	if len(fields) >= 3 {
		candidate := fields[0] + " " + fields[1] + " " + fields[2]
		if ts, err := time.ParseInLocation("Jan 2 15:04:05", candidate, now.Location()); err == nil {
			resolved := time.Date(now.Year(), ts.Month(), ts.Day(), ts.Hour(), ts.Minute(), ts.Second(), 0, now.Location())
			// Handle year rollover (e.g. Dec 31 log entry read on Jan 1).
			if resolved.After(now.Add(24 * time.Hour)) {
				resolved = resolved.AddDate(-1, 0, 0)
			}
			return resolved, true
		}
	}
	return time.Time{}, false
}

// countSSHFailuresFromReader counts failed SSH auth attempts overall and since bootTime.
func countSSHFailuresFromReader(r io.Reader, bootTime, now time.Time) (sinceBoot, total int64) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 512*1024)
	for sc.Scan() {
		line := sc.Text()
		if !isFailedSSHLine(line) {
			continue
		}
		total++
		if ts, ok := parseSyslogTimestamp(line, now); ok && !ts.Before(bootTime) {
			sinceBoot++
		}
	}
	return sinceBoot, total
}

func resolveSSHAuthLogPath(configured string) string {
	if trimmed := strings.TrimSpace(configured); trimmed != "" {
		return trimmed
	}
	for _, cand := range []string{"/host-log/auth.log", "/var/log/auth.log", "/var/log/secure"} {
		if st, err := os.Stat(cand); err == nil && !st.IsDir() {
			return cand
		}
	}
	return ""
}

func (s *Server) getSSHFailureMetrics() SSHFailureMetrics {
	s.sshCache.mu.Lock()
	if !s.sshCache.fetchedAt.IsZero() && time.Since(s.sshCache.fetchedAt) < sshMetricsCacheTTL {
		res := s.sshCache.cached
		s.sshCache.mu.Unlock()
		return res
	}
	s.sshCache.mu.Unlock()

	logPath := resolveSSHAuthLogPath(s.cfg.SSHAuthLogPath)
	metrics := SSHFailureMetrics{}
	if logPath != "" {
		if f, err := os.Open(logPath); err == nil {
			defer f.Close()
			if st, err := f.Stat(); err == nil && st.Size() > maxSSHLogScanBytes {
				_, _ = f.Seek(st.Size()-maxSSHLogScanBytes, io.SeekStart)
			}
			sinceBoot, total := countSSHFailuresFromReader(f, serverStartedAt, time.Now())
			metrics.SinceBoot = sinceBoot
			metrics.Total = total
			metrics.Available = true
		}
	}

	// Keep a persistent high-water total across log rotations in SQLite.
	if s.store != nil {
		if persisted, err := s.store.UpdateCounterMax("ssh_failed_total", metrics.Total); err == nil && persisted > metrics.Total {
			metrics.Total = persisted
		}
	}

	s.sshCache.mu.Lock()
	s.sshCache.fetchedAt = time.Now()
	s.sshCache.cached = metrics
	s.sshCache.mu.Unlock()
	return metrics
}
