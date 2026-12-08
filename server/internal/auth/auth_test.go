package auth

import (
	"errors"
	"fmt"
	"net/http/httptest"
	"testing"
	"time"
)

func TestClientIPUsesRightmostForwardedAddress(t *testing.T) {
	req := httptest.NewRequest("GET", "http://hypercord.test/", nil)
	req.RemoteAddr = "172.30.0.2:41234"
	req.Header.Set("X-Forwarded-For", "198.51.100.77, 203.0.113.88, 192.0.2.44")
	if got := ClientIP(req); got != "192.0.2.44" {
		t.Fatalf("ClientIP() = %q, want rightmost proxy-appended address", got)
	}
}

func TestClientIPFallsBackToSocketPeerForInvalidForwardedHeader(t *testing.T) {
	req := httptest.NewRequest("GET", "http://hypercord.test/", nil)
	req.RemoteAddr = "203.0.113.9:41234"
	req.Header.Set("X-Forwarded-For", "not-an-ip, also-not-an-ip")
	if got := ClientIP(req); got != "203.0.113.9" {
		t.Fatalf("ClientIP() = %q, want socket peer", got)
	}
}

func TestChallengeRequestsAreRateLimitedAndBounded(t *testing.T) {
	manager := NewManager()
	for i := 0; i < maxChallengesPerIP; i++ {
		if !manager.AllowChallenge("198.51.100.10") {
			t.Fatalf("challenge request %d unexpectedly denied", i+1)
		}
	}
	if manager.AllowChallenge("198.51.100.10") {
		t.Fatal("challenge request over per-IP limit was allowed")
	}
	if !manager.AllowChallenge("198.51.100.11") {
		t.Fatal("one client's limit should not block a different client")
	}
	if len(manager.challengeRequests) != 2 {
		t.Fatalf("tracked challenge IPs = %d, want 2", len(manager.challengeRequests))
	}
}

func TestOutstandingChallengeCapacityAndExpiryCleanup(t *testing.T) {
	manager := NewManager()
	for i := 0; i < maxOutstandingChallenges; i++ {
		if _, err := manager.NewChallenge("user", "device"); err != nil {
			t.Fatalf("challenge %d: %v", i+1, err)
		}
	}
	if _, err := manager.NewChallenge("user", "device"); !errors.Is(err, ErrChallengeCapacity) {
		t.Fatalf("expected bounded challenge capacity error, got %v", err)
	}
	manager.mu.Lock()
	for nonce, challenge := range manager.challenges {
		challenge.ExpiresAt = time.Now().Add(-time.Second)
		manager.challenges[nonce] = challenge
	}
	manager.mu.Unlock()
	if _, err := manager.NewChallenge("user", "device"); err != nil {
		t.Fatalf("expired challenges should be pruned before capacity check: %v", err)
	}
	if len(manager.challenges) != 1 {
		t.Fatalf("remaining outstanding challenges = %d, want 1", len(manager.challenges))
	}
}

func TestFailureRateLimitIsBoundedAndGlobal(t *testing.T) {
	manager := NewManager()
	for i := 0; i < maxFailuresPerIP; i++ {
		if !manager.CheckRateLimit("198.51.100.20") {
			t.Fatalf("failure attempt %d unexpectedly rate-limited", i+1)
		}
		manager.RecordFailure("198.51.100.20")
	}
	if manager.CheckRateLimit("198.51.100.20") {
		t.Fatal("per-IP failure limit was not enforced")
	}

	manager = NewManager()
	for i := 0; i < maxGlobalFailuresPerMinute; i++ {
		manager.RecordFailure(fmt.Sprintf("ip-%d", i))
	}
	if manager.CheckRateLimit("203.0.113.99") {
		t.Fatal("global failure limit was not enforced")
	}
	if len(manager.failures) > maxTrackedAuthIPs {
		t.Fatalf("failure map grew beyond hard cap: %d", len(manager.failures))
	}
}

func TestWebSocketTicketsAreSingleUseAndExpire(t *testing.T) {
	manager := NewManager()
	ticket, expiresAt, err := manager.NewWebSocketTicket("user-1", "device-1", "member", "session-hash", func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	if ticket == "" || time.Until(expiresAt) <= 0 || time.Until(expiresAt) > WebSocketTicketTTL {
		t.Fatalf("invalid websocket ticket or expiry: ticket=%q expires=%v", ticket, expiresAt)
	}
	value, ok := manager.ConsumeWebSocketTicket(ticket)
	if !ok {
		t.Fatal("valid websocket ticket was rejected")
	}
	if value.UserID != "user-1" || value.DeviceID != "device-1" || value.Role != "member" || value.SessionTokenHash != "session-hash" {
		t.Fatalf("ticket claims changed: %+v", value)
	}
	if _, ok := manager.ConsumeWebSocketTicket(ticket); ok {
		t.Fatal("websocket ticket was accepted more than once")
	}

	expired, _, err := manager.NewWebSocketTicket("user-2", "device-2", "member", "hash-2", func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := manager.consumeWebSocketTicketAt(expired, time.Now().Add(WebSocketTicketTTL+time.Second)); ok {
		t.Fatal("expired websocket ticket was accepted")
	}
}

func TestWebSocketTicketIssueIsRateLimitedPerDevice(t *testing.T) {
	manager := NewManager()
	if _, _, err := manager.NewWebSocketTicket("user-1", "device-1", "member", "hash-1", func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	if _, _, err := manager.NewWebSocketTicket("user-1", "device-1", "member", "hash-1", func() error { return nil }); !errors.Is(err, ErrWSTicketRateLimited) {
		t.Fatalf("second ticket for same device error = %v, want rate limit", err)
	}
	if _, _, err := manager.NewWebSocketTicket("user-1", "device-2", "member", "hash-2", func() error { return nil }); err != nil {
		t.Fatalf("one device's ticket rate limit affected another device: %v", err)
	}
}

func TestWebSocketTicketCapacityIsBounded(t *testing.T) {
	manager := NewManager()
	now := time.Now()
	for i := 0; i < maxOutstandingWSTickets; i++ {
		manager.webSocketTickets[fmt.Sprintf("ticket-%d", i)] = WebSocketTicket{ExpiresAt: now.Add(time.Minute)}
	}
	if _, _, err := manager.NewWebSocketTicket("user", "device", "member", "hash", func() error { return nil }); !errors.Is(err, ErrWSTicketCapacity) {
		t.Fatalf("capacity error = %v, want ErrWSTicketCapacity", err)
	}
}

func TestExternalFetchRequestsAreRateLimitedAndBounded(t *testing.T) {
	manager := NewManager()
	for i := 0; i < 3; i++ {
		if !manager.AllowExternalFetch("198.51.100.20", 3) {
			t.Fatalf("external fetch %d unexpectedly rejected", i+1)
		}
	}
	if manager.AllowExternalFetch("198.51.100.20", 3) {
		t.Fatal("external fetch over per-IP limit was allowed")
	}
	if !manager.AllowExternalFetch("198.51.100.21", 3) {
		t.Fatal("one IP's fetch limit blocked another IP")
	}
	for i := 0; i < maxGlobalExternalFetches-4; i++ {
		if !manager.AllowExternalFetch(fmt.Sprintf("203.0.113.%d", i%250), 1000) {
			t.Fatalf("global external fetch %d unexpectedly rejected", i+1)
		}
	}
	if manager.AllowExternalFetch("203.0.113.250", 1000) {
		t.Fatal("global external fetch limit was not enforced")
	}
}

func TestAuthAttemptLimitsAreScopedByActionAndIP(t *testing.T) {
	m := NewManager()
	for i := 0; i < 8; i++ {
		if ok, _ := m.AllowAuthAttempt("203.0.113.10", "register"); !ok {
			t.Fatalf("registration attempt %d unexpectedly blocked", i+1)
		}
	}
	if ok, retry := m.AllowAuthAttempt("203.0.113.10", "register"); ok || retry <= 0 {
		t.Fatalf("ninth registration attempt should be rate limited, ok=%v retry=%v", ok, retry)
	}
	if ok, _ := m.AllowAuthAttempt("203.0.113.10", "login"); !ok {
		t.Fatal("registration limit must not block a different auth action")
	}
	if ok, _ := m.AllowAuthAttempt("203.0.113.11", "register"); !ok {
		t.Fatal("registration limit must be scoped by client IP")
	}
}

func TestCaptchaRequiredAfterFailuresAcrossIPsWithoutAccountLockout(t *testing.T) {
	m := NewManager()
	const username = "Sensitive.User"
	if m.CaptchaRequired("203.0.113.1", username) {
		t.Fatal("CAPTCHA should not be required before failures")
	}
	m.RecordFailure("203.0.113.1", username)
	m.RecordFailure("203.0.113.2", username)
	if m.CaptchaRequired("203.0.113.3", username) {
		t.Fatal("CAPTCHA threshold reached too early")
	}
	m.RecordFailure("203.0.113.3", username)
	if !m.CaptchaRequired("203.0.113.4", username) {
		t.Fatal("three failures across different IPs should require CAPTCHA")
	}
	m.ClearAccountFailures(username)
	if m.CaptchaRequired("203.0.113.4", username) {
		t.Fatal("successful authentication should clear account failures")
	}
}

func TestCaptchaGrantIsBoundToIPAccountDeviceActionAndSingleUse(t *testing.T) {
	m := NewManager()
	id, err := m.NewCaptchaChallenge("203.0.113.10", "alice", "device-1", "login")
	if err != nil {
		t.Fatal(err)
	}
	challenge, ok := m.GetCaptchaChallenge(id, "203.0.113.10")
	if !ok || challenge.Action != "login" || challenge.AccountHash == "" {
		t.Fatalf("captcha challenge metadata invalid: %#v, ok=%v", challenge, ok)
	}
	if _, ok := m.GetCaptchaChallenge(id, "203.0.113.11"); ok {
		t.Fatal("challenge must not be readable from a different IP")
	}
	if !m.CompleteCaptchaChallenge(id, "203.0.113.10") {
		t.Fatal("captcha challenge completion failed")
	}
	grant, completed, ok := m.CaptchaStatus(id, "203.0.113.10")
	if !ok || !completed || grant == "" {
		t.Fatalf("completed captcha status invalid: grant=%q completed=%v ok=%v", grant, completed, ok)
	}
	if m.ConsumeCaptchaGrant(grant, "203.0.113.11", "alice", "device-1", "login") {
		t.Fatal("grant must be bound to the original IP")
	}
	if m.ConsumeCaptchaGrant(grant, "203.0.113.10", "bob", "device-1", "login") {
		t.Fatal("grant must be bound to the account")
	}
	if m.ConsumeCaptchaGrant(grant, "203.0.113.10", "alice", "device-2", "login") {
		t.Fatal("grant must be bound to the device")
	}
	if m.ConsumeCaptchaGrant(grant, "203.0.113.10", "alice", "device-1", "register") {
		t.Fatal("grant must be bound to the action")
	}
	if !m.ConsumeCaptchaGrant(grant, "203.0.113.10", "ALICE", "device-1", "login") {
		t.Fatal("valid case-insensitive account-bound grant was rejected")
	}
	if m.ConsumeCaptchaGrant(grant, "203.0.113.10", "alice", "device-1", "login") {
		t.Fatal("captcha grant must be single-use")
	}
}

func TestCaptchaChallengeExpiresAndCannotBePolled(t *testing.T) {
	m := NewManager()
	id, err := m.NewCaptchaChallenge("203.0.113.10", "alice", "device-1", "login")
	if err != nil {
		t.Fatal(err)
	}
	if !m.CompleteCaptchaChallenge(id, "203.0.113.10") {
		t.Fatal("captcha challenge completion failed")
	}
	m.mu.Lock()
	challenge := m.captchaChallenges[id]
	challenge.ExpiresAt = time.Now().Add(-time.Second)
	m.captchaChallenges[id] = challenge
	m.mu.Unlock()
	if _, _, ok := m.CaptchaStatus(id, "203.0.113.10"); ok {
		t.Fatal("expired CAPTCHA challenge must not be pollable")
	}
	if m.ConsumeCaptchaGrant(challenge.Grant, "203.0.113.10", "alice", "device-1", "login") {
		t.Fatal("expired CAPTCHA grant must not be consumable")
	}
}

func TestCaptchaStatusPollingDoesNotConsumeGlobalAuthBudget(t *testing.T) {
	m := NewManager()
	for i := 0; i < 180; i++ {
		if ok, _ := m.AllowAuthAttempt("203.0.113.20", "captcha_status"); !ok {
			t.Fatalf("captcha status poll %d unexpectedly blocked", i+1)
		}
	}
	if ok, retry := m.AllowAuthAttempt("203.0.113.20", "captcha_status"); ok || retry <= 0 {
		t.Fatalf("181st captcha status poll should be rate limited, ok=%v retry=%v", ok, retry)
	}
	m.mu.Lock()
	global := len(m.globalAuthAttempts)
	m.mu.Unlock()
	if global != 0 {
		t.Fatalf("status polling consumed global auth budget: %d", global)
	}
}

func TestNewMCPAPIKeyFormatAndUniqueness(t *testing.T) {
	raw1, pref1, hash1, err := NewMCPAPIKey()
	if err != nil {
		t.Fatal(err)
	}
	raw2, pref2, hash2, err := NewMCPAPIKey()
	if err != nil {
		t.Fatal(err)
	}
	if len(pref1) != len("hcmcp_01234567") || raw1 == raw2 || pref1 == pref2 || hash1 == hash2 {
		t.Fatalf("invalid or colliding MCP API keys: %q / %q", pref1, pref2)
	}
	if HashString(raw1) != hash1 || len(raw1) < 50 {
		t.Fatalf("hash mismatch or key too short: len=%d", len(raw1))
	}
}

func TestMCPAuthFailureAndRequestRateLimits(t *testing.T) {
	m := NewManager()
	for i := 0; i < maxMCPAuthFailuresPerIP; i++ {
		if !m.CheckMCPAuthFailureLimit("198.51.100.50") {
			t.Fatalf("auth failure check %d unexpectedly blocked", i+1)
		}
		m.RecordMCPAuthFailure("198.51.100.50")
	}
	if m.CheckMCPAuthFailureLimit("198.51.100.50") {
		t.Fatal("expected IP to be blocked after max MCP auth failures")
	}
	if !m.CheckMCPAuthFailureLimit("198.51.100.51") {
		t.Fatal("another IP should not be blocked")
	}

	for i := 0; i < maxMCPRequestsPerKey; i++ {
		if !m.AllowMCPRequest("198.51.100.50", "hcmcp_11223344") {
			t.Fatalf("request %d unexpectedly rate limited", i+1)
		}
	}
	if m.AllowMCPRequest("198.51.100.50", "hcmcp_11223344") {
		t.Fatal("expected per-key MCP rate limit to trigger")
	}
	if !m.AllowMCPRequest("198.51.100.50", "hcmcp_55667788") {
		t.Fatal("different key prefix should have independent bucket")
	}
}

func TestMCPWebSocketTicketPreservesChannelGrant(t *testing.T) {
	for _, tc := range []struct {
		name  string
		grant []string
	}{
		{"unrestricted", nil},
		{"none", []string{}},
		{"restricted", []string{"general"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manager := NewManager()
			ticket, _, err := manager.NewMCPWebSocketTicket("user", "device", "member", "key", "hash-fixture", "bot-fixture", []string{"chat:read"}, tc.grant)
			if err != nil {
				t.Fatal(err)
			}
			if len(tc.grant) != 0 {
				tc.grant[0] = "changed"
			}
			value, ok := manager.ConsumeWebSocketTicket(ticket)
			if !ok || (value.AllowedChannels == nil) != (tc.grant == nil) || len(value.AllowedChannels) != len(tc.grant) {
				t.Fatalf("channel grant changed: %#v", value.AllowedChannels)
			}
			if value.MCPKeyHash != "hash-fixture" || value.MCPBotID != "bot-fixture" {
				t.Fatal("ticket lost credential binding")
			}
			if len(value.AllowedChannels) != 0 && value.AllowedChannels[0] != "general" {
				t.Fatal("ticket aliased caller slice")
			}
		})
	}
}
