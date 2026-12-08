package e2e

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// TestLiveWebBrowser exercises the actual built web client against the real
// HTTP/WS server and a fresh SQLite database. CI opts in explicitly.
func TestLiveWebBrowser(t *testing.T) {
	if os.Getenv("HC_RUN_BROWSER_E2E") != "1" {
		t.Skip("set HC_RUN_BROWSER_E2E=1 to run the real Firefox browser gate")
	}
	ts, webDir := startE2EServer(t)
	if _, err := os.Stat(filepath.Join(webDir, "index.html")); err != nil {
		t.Fatalf("build the current web client first: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", filepath.Join("..", "..", "web", "e2e", "live-app", "run-firefox.mjs"))
	cmd.Env = append(os.Environ(), "HC_TEST_URL="+ts.URL, "HC_TEST_SETUP_TOKEN=e2e-setup-token")
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("real browser regression failed: %v\n%s", err, output)
	}
	t.Logf("%s", output)
}
