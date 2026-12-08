package api

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hypercord/server/internal/auth"
	"hypercord/server/internal/config"
	"hypercord/server/internal/e2ee"
	"hypercord/server/internal/store"
	"hypercord/server/internal/ws"
)

func TestSecurityV2RecoveryCodesAuditPrometheusPQCAndSSH(t *testing.T) {
	dir := t.TempDir()
	sshLogPath := filepath.Join(dir, "auth.log")
	bootLine := time.Now().UTC().Add(time.Second).Format(time.RFC3339)
	oldLine := time.Now().UTC().Add(-2 * time.Hour).Format(time.RFC3339)
	if err := os.WriteFile(sshLogPath, []byte(
		oldLine+" host sshd[10]: Failed password for root from 198.51.100.1 port 22\n"+
			bootLine+" host sshd[11]: Failed password for invalid user admin from 198.51.100.2 port 22\n"+
			bootLine+" host sshd[12]: Invalid user test from 198.51.100.3 port 22\n",
	), 0o600); err != nil {
		t.Fatal(err)
	}

	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	am := auth.NewManager()
	hub := ws.NewHub(st, nil)
	cfg := config.Config{
		MCPEnabled:     true,
		MaxUsers:       10,
		MaxBots:        10,
		AppVersion:     "2.0.0",
		SSHAuthLogPath: sshLogPath,
	}
	srv := NewServer(cfg, st, am, hub, nil)
	h := srv.Routes()

	adminID := "u-sec-admin"
	u := store.User{
		UserID: adminID, Username: "secadmin", DisplayName: "Sec Admin", Role: "admin",
		KdfSalt: "0123456789abcdef0123456789abcdef", AuthPubkey: make([]byte, 32), IdentityPubkey: make([]byte, 32),
		EncKeyBundle: "{}", BundleVersion: 2, CreatedAt: 100, TotpVerified: true, TotpSecret: "JBSWY3DPEHPK3PXP",
	}
	d := store.Device{DeviceID: "dev-sec-1", UserID: adminID, DeviceName: "Web", CreatedAt: 100, LastSeenAt: 100}
	if err := st.CreateUserByAdmin(10, u, d, nil); err != nil {
		t.Fatal(err)
	}
	rawTok, hashTok, _ := auth.NewToken()
	if err := st.CreateSession(hashTok, adminID, d.DeviceID, time.Now().Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}

	// 1) /healthz returns version
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), `"version":"2.0.0"`) {
		t.Fatalf("unexpected /healthz: %d %s", rr.Code, rr.Body.String())
	}

	// 2) /api/status returns version + SSH failed counters (since boot & total)
	req := httptest.NewRequest(http.MethodGet, "/api/status", nil)
	req.Header.Set("Authorization", "Bearer "+rawTok)
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("/api/status failed: %d %s", rr.Code, rr.Body.String())
	}
	var statusBody map[string]any
	_ = json.Unmarshal(rr.Body.Bytes(), &statusBody)
	if statusBody["version"] != "2.0.0" || statusBody["ssh_failed_total"].(float64) != 3 || statusBody["ssh_failed_since_boot"].(float64) != 2 {
		t.Fatalf("unexpected status metrics: %+v", statusBody)
	}

	// 3) Generate TOTP recovery codes and consume one via /api/auth/login-totp
	req = httptest.NewRequest(http.MethodPost, "/api/users/me/totp/recovery-codes", nil)
	req.Header.Set("Authorization", "Bearer "+rawTok)
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusCreated {
		t.Fatalf("generate recovery codes failed: %d %s", rr.Code, rr.Body.String())
	}
	var recResp struct {
		Codes []string `json:"codes"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &recResp)
	if len(recResp.Codes) != 8 {
		t.Fatalf("expected 8 recovery codes, got %d", len(recResp.Codes))
	}

	loginPayload, _ := json.Marshal(map[string]string{
		"username":  "secadmin",
		"device_id": "dev-sec-recovery",
		"code":      recResp.Codes[0],
	})
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodPost, "/api/auth/login-totp", bytes.NewReader(loginPayload)))
	if rr.Code != http.StatusOK {
		t.Fatalf("expected recovery code login to succeed, got %d: %s", rr.Code, rr.Body.String())
	}
	// Replay of used recovery code must fail closed!
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodPost, "/api/auth/login-totp", bytes.NewReader(loginPayload)))
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("expected reused recovery code to return 401, got %d", rr.Code)
	}

	// 4) Register FIPS 203 ML-KEM-1024 public key
	_, mlPub, err := e2ee.GenerateMLKEM1024KeyPair()
	if err != nil {
		t.Fatal(err)
	}
	pqcBody, _ := json.Marshal(map[string]string{"pqc_kem_pubkey": base64.RawURLEncoding.EncodeToString(mlPub)})
	req = httptest.NewRequest(http.MethodPut, "/api/users/me/pqc-key", bytes.NewReader(pqcBody))
	req.Header.Set("Authorization", "Bearer "+rawTok)
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("set pqc key failed: %d %s", rr.Code, rr.Body.String())
	}

	// 5) Admin audit log & Prometheus metrics endpoints
	req = httptest.NewRequest(http.MethodGet, "/api/admin/audit-logs", nil)
	req.Header.Set("Authorization", "Bearer "+rawTok)
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), "totp_recovery_used") || !strings.Contains(rr.Body.String(), "pqc_key_registered") {
		t.Fatalf("unexpected audit log: %d %s", rr.Code, rr.Body.String())
	}

	req = httptest.NewRequest(http.MethodGet, "/api/admin/metrics/prometheus", nil)
	req.Header.Set("Authorization", "Bearer "+rawTok)
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), "hypercord_ssh_failed_total 3") {
		t.Fatalf("unexpected prometheus metrics: %d %s", rr.Code, rr.Body.String())
	}
}
