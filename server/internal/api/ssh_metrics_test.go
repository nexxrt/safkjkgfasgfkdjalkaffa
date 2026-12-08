package api

import (
	"strings"
	"testing"
	"time"
)

func TestCountSSHFailuresFromReaderISOAndBSD(t *testing.T) {
	boot := time.Date(2026, 12, 6, 3, 0, 0, 0, time.UTC)
	now := time.Date(2026, 12, 6, 3, 30, 0, 0, time.UTC)

	logSample := strings.Join([]string{
		"2026-12-06T02:15:00Z vps sshd[1001]: Failed password for invalid user root from 198.51.100.10 port 50122 ssh2",
		"2026-12-06T02:59:59Z vps sshd[1002]: Invalid user admin from 198.51.100.11 port 50123",
		"2026-12-06T03:05:10Z vps sshd[1003]: Accepted publickey for hcadmin from 203.0.113.5 port 44312 ssh2",
		"2026-12-06T03:10:00Z vps sshd[1004]: Failed password for hcadmin from 198.51.100.12 port 50124 ssh2",
		"2026-12-06T03:12:45Z vps sshd[1005]: Connection closed by authenticating user root 198.51.100.13 port 50125 [preauth]",
		"Dec  6 03:20:00 vps sshd[1006]: Failed publickey for ubuntu from 198.51.100.14 port 50126 ssh2",
		"2026-12-06T03:21:00Z vps systemd[1]: Started HyperCord.",
	}, "\n")

	sinceBoot, total := countSSHFailuresFromReader(strings.NewReader(logSample), boot, now)
	if total != 5 {
		t.Fatalf("expected 5 total SSH failures, got %d", total)
	}
	if sinceBoot != 3 {
		t.Fatalf("expected 3 SSH failures since boot, got %d", sinceBoot)
	}
}
