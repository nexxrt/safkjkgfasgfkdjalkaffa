package api

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"hypercord/server/internal/config"
	"hypercord/server/internal/store"
)

func TestSSHMetricsComprehensiveParsingRotationAndSafety(t *testing.T) {
	now := time.Date(2026, time.January, 1, 0, 10, 0, 0, time.UTC)
	boot := time.Date(2026, time.January, 1, 0, 5, 0, 0, time.UTC)

	// 1. Burst deduplication (Invalid user + Failed password + Connection closed on SAME sshd[PID] = 1 attempt, NOT 3!)
	//    + BSD syslog year rollover (Dec 31 read on Jan 1)
	//    + oversized 600 KiB line must NOT abort scanning later lines!
	hugeLine := "Jan  1 00:06:00 host kernel: " + strings.Repeat("X", 600*1024)
	logBody := strings.Join([]string{
		"Dec 31 23:55:00 host sshd[101]: Invalid user ghost from 203.0.113.10 port 50001",
		"Dec 31 23:55:00 host sshd[101]: Failed password for invalid user ghost from 203.0.113.10 port 50001 ssh2",
		"Dec 31 23:55:01 host sshd[101]: Connection closed by authenticating user ghost 203.0.113.10 port 50001 [preauth]",
		hugeLine,
		"Jan  1 00:07:00 host sshd[202]: Failed publickey for root from 203.0.113.11 port 50002 ssh2",
		"Jan  1 00:08:00 host sshd[203]: Failed keyboard-interactive/pam for admin from 203.0.113.12 port 50003 ssh2",
		"Jan  1 00:08:30 host app[999]: Failed password in unrelated non-sshd service",
	}, "\n")

	sinceBoot, total := countSSHFailuresFromReader(strings.NewReader(logBody), boot, now)
	if total != 3 {
		t.Fatalf("expected 3 deduplicated SSH failures (1 burst + 2 distinct), got %d", total)
	}
	if sinceBoot != 2 {
		t.Fatalf("expected 2 failures since Jan 1 00:05 boot (Dec 31 rolled back to 2025), got %d", sinceBoot)
	}

	// 2. Leap day Feb 29 parsing on a leap year (2024) stays Feb 29 (not normalized to Mar 1).
	leapNow := time.Date(2024, time.March, 1, 1, 0, 0, 0, time.UTC)
	ts, ok := parseSyslogTimestamp("Feb 29 23:59:00 host sshd[1]: Failed password for root", leapNow)
	if !ok || ts.Month() != time.February || ts.Day() != 29 || ts.Year() != 2024 {
		t.Fatalf("expected Feb 29 2024, got ok=%v ts=%v", ok, ts)
	}

	// 3. Directory / missing path fail safely.
	if got := resolveSSHAuthLogPath(t.TempDir()); got != "" {
		t.Fatalf("expected directory path to be rejected, got %q", got)
	}
	if got := resolveSSHAuthLogPath(filepath.Join(t.TempDir(), "missing.log")); got != "" {
		t.Fatalf("expected missing path to be rejected, got %q", got)
	}

	// 4. End-to-end logrotate accumulation (total MUST keep increasing after auth.log rotates to fewer lines!).
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	logFile := filepath.Join(dir, "auth.log")

	var firstLog bytes.Buffer
	for i := 0; i < 5; i++ {
		firstLog.WriteString(time.Now().UTC().Format(time.RFC3339) + " host sshd[" + string(rune('1'+i)) + "00]: Failed password for root from 1.2.3.4\n")
	}
	if err := os.WriteFile(logFile, firstLog.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	srv := &Server{cfg: config.Config{SSHAuthLogPath: logFile}, store: st}
	m1 := srv.getSSHFailureMetrics()
	if !m1.Available || m1.Total != 5 {
		t.Fatalf("initial ssh metrics mismatch: %+v", m1)
	}

	// Simulate logrotate: file now contains only 2 fresh entries (< prior 5).
	srv.sshCache.mu.Lock()
	srv.sshCache.fetchedAt = time.Time{} // expire cache
	srv.sshCache.mu.Unlock()
	var rotatedLog bytes.Buffer
	for i := 0; i < 2; i++ {
		rotatedLog.WriteString(time.Now().UTC().Format(time.RFC3339) + " host sshd[" + string(rune('7'+i)) + "00]: Failed password for root from 1.2.3.5\n")
	}
	if err := os.WriteFile(logFile, rotatedLog.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	m2 := srv.getSSHFailureMetrics()
	if !m2.Available || m2.Total != 7 {
		t.Fatalf("expected post-logrotate total to accumulate to 7 (5+2), got %+v", m2)
	}

	// 5. Concurrent reads under -race.
	var wg sync.WaitGroup
	for g := 0; g < 10; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = srv.getSSHFailureMetrics()
		}()
	}
	wg.Wait()
}
