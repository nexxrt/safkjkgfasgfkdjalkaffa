package api

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"sync"
	"time"
)

const (
	maxSSHLogScanBytes  = 8 << 20 // Bounded read of last 8 MiB to keep latency & memory bounded.
	maxSSHLineKeepBytes = 16 * 1024
	sshMetricsCacheTTL  = 15 * time.Second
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

// hasSSHDProgramTag reports whether the syslog program/tag token belongs to OpenSSH
// (e.g. "sshd[1234]:", "sshd:", "sshd-session[1234]:"), avoiding false matches on unrelated
// services whose message text mentions "sshd" (such as "non-sshd").
func hasSSHDProgramTag(line string) bool {
	fields := strings.Fields(line)
	limit := len(fields)
	if limit > 5 {
		limit = 5
	}
	for i := 0; i < limit; i++ {
		f := fields[i]
		if strings.HasPrefix(f, "sshd:") || strings.HasPrefix(f, "sshd[") || strings.HasPrefix(f, "sshd-") {
			return true
		}
	}
	return false
}

// isFailedSSHLine matches standard OpenSSH authentication failure entries in auth.log / secure.
func isFailedSSHLine(line string) bool {
	if !hasSSHDProgramTag(line) {
		return false
	}
	return strings.Contains(line, "Failed password") ||
		strings.Contains(line, "Failed publickey") ||
		strings.Contains(line, "Failed keyboard-interactive") ||
		strings.Contains(line, "Invalid user") ||
		strings.Contains(line, "Connection closed by authenticating user") ||
		strings.Contains(line, "Disconnected from authenticating user") ||
		strings.Contains(line, "maximum authentication attempts exceeded")
}

// extractSSHDPID extracts the bracketed PID token from e.g. "sshd[12345]:" or "sshd-session[12345]:".
func extractSSHDPID(line string) string {
	idx := strings.Index(line, "sshd")
	if idx < 0 {
		return ""
	}
	rest := line[idx:]
	open := strings.IndexByte(rest, '[')
	if open < 0 || open > 20 {
		return ""
	}
	closeIdx := strings.IndexByte(rest[open+1:], ']')
	if closeIdx <= 0 || closeIdx > 12 {
		return ""
	}
	return rest[open+1 : open+1+closeIdx]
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
		// Try current year first (handles Feb 29 on leap years accurately without silently shifting to Mar 1).
		for _, yearOffset := range []int{0, -1} {
			year := now.Year() + yearOffset
			withYear := time.Date(year, 1, 1, 0, 0, 0, 0, now.Location()).Format("2006") + " " + candidate
			if resolved, err := time.ParseInLocation("2006 Jan 2 15:04:05", withYear, now.Location()); err == nil {
				if yearOffset == 0 && resolved.After(now.Add(24*time.Hour)) {
					continue
				}
				return resolved, true
			}
		}
	}
	return time.Time{}, false
}

// readBoundedLine reads one newline-delimited line of arbitrary length without failing with ErrTooLong.
// Bytes beyond maxSSHLineKeepBytes on a single line are drained and discarded.
func readBoundedLine(br *bufio.Reader) (string, bool, error) {
	var buf bytes.Buffer
	for {
		chunk, err := br.ReadSlice('\n')
		if len(chunk) > 0 && buf.Len() < maxSSHLineKeepBytes {
			rem := maxSSHLineKeepBytes - buf.Len()
			if len(chunk) > rem {
				buf.Write(chunk[:rem])
			} else {
				buf.Write(chunk)
			}
		}
		if err == nil {
			s := strings.TrimRight(buf.String(), "\r\n")
			return s, true, nil
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if errors.Is(err, io.EOF) {
			if buf.Len() > 0 {
				return strings.TrimRight(buf.String(), "\r\n"), true, nil
			}
			return "", false, io.EOF
		}
		return "", false, err
	}
}

// countSSHFailuresFromReader counts failed SSH auth attempts overall and since bootTime.
// Multiple OpenSSH log lines for the same sshd[PID] within a 2-second authentication burst
// (e.g. "Invalid user" + "Failed password" + "Connection closed by authenticating user") are
// coalesced into a single failed attempt, unless a second distinct "Failed password"/"Failed publickey"
// line occurs for that PID.
func countSSHFailuresFromReader(r io.Reader, bootTime, now time.Time) (sinceBoot, total int64) {
	br := bufio.NewReaderSize(r, 64*1024)
	type pidSeen struct {
		ts         time.Time
		hasPrimary bool
	}
	recentByPID := make(map[string]pidSeen, 64)

	for {
		line, ok, err := readBoundedLine(br)
		if !ok {
			if err != nil {
				break
			}
			break
		}
		if !isFailedSSHLine(line) {
			continue
		}
		ts, hasTS := parseSyslogTimestamp(line, now)
		isPrimary := strings.Contains(line, "Failed password") ||
			strings.Contains(line, "Failed publickey") ||
			strings.Contains(line, "Failed keyboard-interactive") ||
			strings.Contains(line, "maximum authentication attempts exceeded")

		if pid := extractSSHDPID(line); pid != "" && hasTS {
			if prev, exists := recentByPID[pid]; exists {
				delta := ts.Sub(prev.ts)
				if delta < 0 {
					delta = -delta
				}
				if delta <= 2*time.Second {
					// Secondary lines ("Invalid user", "Connection closed...") within 2s of an
					// already-counted event for the same PID belong to the same auth attempt.
					if !isPrimary {
						continue
					}
					// If we previously counted only a secondary line ("Invalid user") and now see
					// the matching primary "Failed password" within 2s, upgrade without double-counting.
					if !prev.hasPrimary {
						recentByPID[pid] = pidSeen{ts: ts, hasPrimary: true}
						continue
					}
				}
			}
			if len(recentByPID) > 4096 {
				clear(recentByPID)
			}
			recentByPID[pid] = pidSeen{ts: ts, hasPrimary: isPrimary}
		}

		total++
		if hasTS && !ts.Before(bootTime) {
			sinceBoot++
		}
	}
	return sinceBoot, total
}

func isSafeRegularFile(path string) bool {
	st, err := os.Lstat(path)
	if err != nil {
		return false
	}
	return st.Mode().IsRegular()
}

func isReadableRegularFile(path string) bool {
	if !isSafeRegularFile(path) {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	_ = f.Close()
	return true
}

func resolveSSHAuthLogPath(configured string) string {
	if trimmed := strings.TrimSpace(configured); trimmed != "" {
		if isReadableRegularFile(trimmed) {
			return trimmed
		}
		return ""
	}
	for _, cand := range []string{
		"/host-log/auth.log",
		"/host-log/secure",
		"/data/ssh-auth.log",
		"/data/ssh-failed-count.json",
		"/var/log/auth.log",
		"/var/log/secure",
	} {
		if isReadableRegularFile(cand) {
			return cand
		}
	}
	return ""
}

func parseSSHJSONCounter(raw []byte) (sinceBoot, total int64, ok bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return 0, 0, false
	}
	var obj struct {
		SinceBoot int64 `json:"since_boot"`
		Total     int64 `json:"total"`
	}
	if err := json.Unmarshal(trimmed, &obj); err != nil {
		return 0, 0, false
	}
	if obj.SinceBoot < 0 {
		obj.SinceBoot = 0
	}
	if obj.Total < obj.SinceBoot {
		obj.Total = obj.SinceBoot
	}
	return obj.SinceBoot, obj.Total, true
}

func (s *Server) getSSHFailureMetrics() SSHFailureMetrics {
	s.sshCache.mu.Lock()
	defer s.sshCache.mu.Unlock()
	if !s.sshCache.fetchedAt.IsZero() && time.Since(s.sshCache.fetchedAt) < sshMetricsCacheTTL {
		return s.sshCache.cached
	}

	logPath := resolveSSHAuthLogPath(s.cfg.SSHAuthLogPath)
	metrics := SSHFailureMetrics{}
	if logPath != "" {
		if f, err := os.Open(logPath); err == nil {
			defer f.Close()
			if st, err := f.Stat(); err == nil && st.Mode().IsRegular() {
				if strings.HasSuffix(strings.ToLower(logPath), ".json") && st.Size() <= 16*1024 {
					if raw, readErr := io.ReadAll(io.LimitReader(f, 16*1024)); readErr == nil {
						if sb, tot, ok := parseSSHJSONCounter(raw); ok {
							metrics.SinceBoot = sb
							metrics.Total = tot
							metrics.Available = true
						}
					}
				} else {
					var reader io.Reader = f
					if st.Size() > maxSSHLogScanBytes {
						if _, seekErr := f.Seek(st.Size()-maxSSHLogScanBytes, io.SeekStart); seekErr == nil {
							br := bufio.NewReaderSize(f, 64*1024)
							// Discard the partial line landed on after seeking to mid-file.
							_, _, _ = readBoundedLine(br)
							reader = br
						}
					}
					sinceBoot, total := countSSHFailuresFromReader(reader, serverStartedAt, time.Now())
					metrics.SinceBoot = sinceBoot
					metrics.Total = total
					metrics.Available = true
				}
			}
		}
	}

	// Accumulate total across log rotations atomically in SQLite so logrotate never freezes the total.
	if s.store != nil && metrics.Available {
		if acc, err := s.store.AccumulateLogCounter("ssh_failed_total", "ssh_failed_last_file", metrics.Total); err == nil {
			metrics.Total = acc
		}
	} else if s.store != nil {
		if persisted, err := s.store.UpdateCounterMax("ssh_failed_total", 0); err == nil && persisted > 0 {
			metrics.Total = persisted
		}
	}

	s.sshCache.fetchedAt = time.Now()
	s.sshCache.cached = metrics
	return metrics
}
