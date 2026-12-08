package auth

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	ChallengeTTL               = 30 * time.Second
	SessionTTL                 = 30 * 24 * time.Hour
	maxTrackedAuthIPs          = 4096
	maxTrackedAuthAccounts     = 8192
	maxFailuresPerIP           = 5
	maxGlobalFailuresPerMinute = 120
	captchaFailureThreshold    = 3
	AuthCaptchaChallengeTTL    = 5 * time.Minute
	maxOutstandingCaptcha      = 2048
	maxGlobalAuthAttempts      = 600
	maxChallengesPerIP         = 10
	maxGlobalChallengesMinute  = 120
	maxOutstandingChallenges   = 2048
	WebSocketTicketTTL         = 30 * time.Second
	maxOutstandingWSTickets    = 2048
	maxTrackedWSTicketDevices  = 4096
	maxGlobalExternalFetches   = 300
	wsTicketDeviceInterval     = time.Second
	wsTicketDeviceRetention    = time.Minute
	maxMCPRequestsPerKey       = 120
	maxMCPGlobalRequests       = 600
	maxMCPAuthFailuresPerIP    = 10
)

var (
	ErrChallengeCapacity    = errors.New("challenge capacity reached")
	ErrCaptchaCapacity      = errors.New("captcha challenge capacity reached")
	ErrWSTicketCapacity     = errors.New("websocket ticket capacity reached")
	ErrWSTicketRateLimited  = errors.New("websocket ticket rate limit exceeded")
	ErrWSTicketUnauthorized = errors.New("websocket ticket authority invalid")
)

type Challenge struct {
	Nonce     string
	Username  string
	DeviceID  string
	ExpiresAt time.Time
}

type CaptchaChallenge struct {
	IP          string
	AccountHash string
	DeviceID    string
	Action      string
	ExpiresAt   time.Time
	Completed   bool
	Grant       string
}

type WebSocketTicket struct {
	UserID           string
	DeviceID         string
	Role             string
	SessionTokenHash string
	MCPKeyID         string
	MCPKeyHash       string `json:"-"` // Internal binding; never serialized.
	MCPBotID         string
	AllowedChannels  []string // nil: unrestricted; non-nil empty: deny all.
	Scopes           []string
	ExpiresAt        time.Time
}

type wsTicketIssuance struct {
	at               time.Time
	userID           string
	sessionTokenHash string
}

type Manager struct {
	mu                      sync.Mutex
	challenges              map[string]Challenge
	failures                map[string][]time.Time
	accountFailures         map[string][]time.Time
	globalFailures          []time.Time
	authAttempts            map[string][]time.Time
	globalAuthAttempts      []time.Time
	captchaChallenges       map[string]CaptchaChallenge
	captchaGrants           map[string]string
	challengeRequests       map[string][]time.Time
	globalChallengeRequests []time.Time
	webSocketTickets        map[string]WebSocketTicket
	wsTicketIssuedAt        map[string]wsTicketIssuance
	externalFetchRequests   map[string][]time.Time
	globalExternalFetches   []time.Time
	mcpRequests             map[string][]time.Time
	globalMCPRequests       []time.Time
	mcpAuthFailures         map[string][]time.Time
	webAuthnChallenges      map[string]WebAuthnChallenge
}

func NewManager() *Manager {
	return &Manager{
		challenges:            make(map[string]Challenge),
		failures:              make(map[string][]time.Time),
		accountFailures:       make(map[string][]time.Time),
		authAttempts:          make(map[string][]time.Time),
		captchaChallenges:     make(map[string]CaptchaChallenge),
		captchaGrants:         make(map[string]string),
		challengeRequests:     make(map[string][]time.Time),
		webSocketTickets:      make(map[string]WebSocketTicket),
		wsTicketIssuedAt:      make(map[string]wsTicketIssuance),
		externalFetchRequests: make(map[string][]time.Time),
		mcpRequests:           make(map[string][]time.Time),
		mcpAuthFailures:       make(map[string][]time.Time),
	}
}

func pruneTimes(values []time.Time, cutoff time.Time) []time.Time {
	kept := values[:0]
	for _, value := range values {
		if value.After(cutoff) {
			kept = append(kept, value)
		}
	}
	return kept
}

func (m *Manager) pruneLocked(now time.Time) {
	cutoff := now.Add(-time.Minute)
	m.globalFailures = pruneTimes(m.globalFailures, cutoff)
	m.globalChallengeRequests = pruneTimes(m.globalChallengeRequests, cutoff)
	m.globalExternalFetches = pruneTimes(m.globalExternalFetches, cutoff)
	for ip, values := range m.failures {
		if kept := pruneTimes(values, cutoff); len(kept) == 0 {
			delete(m.failures, ip)
		} else {
			m.failures[ip] = kept
		}
	}
	accountCutoff := now.Add(-15 * time.Minute)
	for account, values := range m.accountFailures {
		if kept := pruneTimes(values, accountCutoff); len(kept) == 0 {
			delete(m.accountFailures, account)
		} else {
			m.accountFailures[account] = kept
		}
	}
	m.globalAuthAttempts = pruneTimes(m.globalAuthAttempts, cutoff)
	for key, values := range m.authAttempts {
		if kept := pruneTimes(values, now.Add(-time.Hour)); len(kept) == 0 {
			delete(m.authAttempts, key)
		} else {
			m.authAttempts[key] = kept
		}
	}
	for ip, values := range m.challengeRequests {
		if kept := pruneTimes(values, cutoff); len(kept) == 0 {
			delete(m.challengeRequests, ip)
		} else {
			m.challengeRequests[ip] = kept
		}
	}
	for ip, values := range m.externalFetchRequests {
		if kept := pruneTimes(values, cutoff); len(kept) == 0 {
			delete(m.externalFetchRequests, ip)
		} else {
			m.externalFetchRequests[ip] = kept
		}
	}
	m.globalMCPRequests = pruneTimes(m.globalMCPRequests, cutoff)
	for key, values := range m.mcpRequests {
		if kept := pruneTimes(values, cutoff); len(kept) == 0 {
			delete(m.mcpRequests, key)
		} else {
			m.mcpRequests[key] = kept
		}
	}
	for ip, values := range m.mcpAuthFailures {
		if kept := pruneTimes(values, cutoff); len(kept) == 0 {
			delete(m.mcpAuthFailures, ip)
		} else {
			m.mcpAuthFailures[ip] = kept
		}
	}
	for id, challenge := range m.captchaChallenges {
		if !challenge.ExpiresAt.After(now) {
			if challenge.Grant != "" {
				delete(m.captchaGrants, challenge.Grant)
			}
			delete(m.captchaChallenges, id)
		}
	}
	for nonce, challenge := range m.challenges {
		if !challenge.ExpiresAt.After(now) {
			delete(m.challenges, nonce)
		}
	}
	for ticket, value := range m.webSocketTickets {
		if !value.ExpiresAt.After(now) {
			delete(m.webSocketTickets, ticket)
		}
	}
	for deviceID, issuedAt := range m.wsTicketIssuedAt {
		if now.Sub(issuedAt.at) >= wsTicketDeviceRetention {
			delete(m.wsTicketIssuedAt, deviceID)
		}
	}
	for challenge, value := range m.webAuthnChallenges {
		if !value.ExpiresAt.After(now) {
			delete(m.webAuthnChallenges, challenge)
		}
	}
}

func (m *Manager) CheckRateLimit(ip string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	m.pruneLocked(now)
	if ip == "" {
		ip = "unknown"
	}
	if len(m.globalFailures) >= maxGlobalFailuresPerMinute {
		return false
	}
	if len(m.failures[ip]) >= maxFailuresPerIP {
		return false
	}
	if _, exists := m.failures[ip]; !exists && len(m.failures) >= maxTrackedAuthIPs {
		return false
	}
	return true
}

func accountFailureKey(username string) string {
	return HashString(strings.ToLower(strings.TrimSpace(username)))
}

func (m *Manager) RecordFailure(ip string, usernames ...string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	m.pruneLocked(now)
	if ip == "" {
		ip = "unknown"
	}
	m.globalFailures = append(m.globalFailures, now)
	if _, exists := m.failures[ip]; exists {
		m.failures[ip] = append(m.failures[ip], now)
	} else if len(m.failures) < maxTrackedAuthIPs {
		m.failures[ip] = []time.Time{now}
	}
	if len(usernames) == 0 || strings.TrimSpace(usernames[0]) == "" {
		return
	}
	key := accountFailureKey(usernames[0])
	if _, exists := m.accountFailures[key]; !exists && len(m.accountFailures) >= maxTrackedAuthAccounts {
		return
	}
	m.accountFailures[key] = append(m.accountFailures[key], now)
}

// AllowAuthAttempt bounds request volume independently of whether the request succeeds.
// Account failures trigger step-up CAPTCHA, not a hard account lockout.
func (m *Manager) AllowAuthAttempt(ip, action string) (bool, time.Duration) {
	now := time.Now()
	window, limit := authAttemptPolicy(action)
	if ip == "" {
		ip = "unknown"
	}
	key := ip + "\x00" + action
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pruneLocked(now)
	if action != "captcha_status" && len(m.globalAuthAttempts) >= maxGlobalAuthAttempts {
		return false, time.Second
	}
	if _, exists := m.authAttempts[key]; !exists && len(m.authAttempts) >= maxTrackedAuthIPs*2 {
		return false, time.Minute
	}
	cutoff := now.Add(-window)
	values := pruneTimes(m.authAttempts[key], cutoff)
	if len(values) >= limit {
		return false, values[0].Add(window).Sub(now)
	}
	values = append(values, now)
	m.authAttempts[key] = values
	if action != "captcha_status" {
		m.globalAuthAttempts = append(m.globalAuthAttempts, now)
	}
	return true, 0
}

func authAttemptPolicy(action string) (time.Duration, int) {
	switch action {
	case "setup":
		return time.Hour, 3
	case "register":
		return time.Hour, 8
	case "verify_totp":
		return 15 * time.Minute, 10
	case "login", "login_challenge":
		return 15 * time.Minute, 30
	case "prelogin":
		return 15 * time.Minute, 40
	case "captcha_challenge":
		return 5 * time.Minute, 10
	case "captcha_complete":
		return 5 * time.Minute, 5
	case "captcha_status":
		return 5 * time.Minute, 180
	default:
		return 15 * time.Minute, 20
	}
}

func (m *Manager) CaptchaRequired(ip, username string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	m.pruneLocked(now)
	if ip == "" {
		ip = "unknown"
	}
	if len(m.failures[ip]) >= captchaFailureThreshold {
		return true
	}
	if strings.TrimSpace(username) == "" {
		return false
	}
	return len(m.accountFailures[accountFailureKey(username)]) >= captchaFailureThreshold
}

func (m *Manager) ClearAccountFailures(username string) {
	if strings.TrimSpace(username) == "" {
		return
	}
	m.mu.Lock()
	delete(m.accountFailures, accountFailureKey(username))
	m.mu.Unlock()
}

func (m *Manager) NewCaptchaChallenge(ip, username, deviceID, action string) (string, error) {
	if ip == "" {
		ip = "unknown"
	}
	if strings.TrimSpace(username) == "" || strings.TrimSpace(action) == "" {
		return "", errors.New("captcha challenge requires username and action")
	}
	now := time.Now()
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pruneLocked(now)
	accountHash := accountFailureKey(username)
	for id, challenge := range m.captchaChallenges {
		if challenge.IP == ip && challenge.AccountHash == accountHash && challenge.DeviceID == deviceID && challenge.Action == action && !challenge.Completed && challenge.ExpiresAt.After(now) {
			return id, nil
		}
	}
	if len(m.captchaChallenges) >= maxOutstandingCaptcha {
		return "", ErrCaptchaCapacity
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	id := base64.RawURLEncoding.EncodeToString(buf)
	m.captchaChallenges[id] = CaptchaChallenge{
		IP: ip, AccountHash: accountHash, DeviceID: deviceID,
		Action: action, ExpiresAt: now.Add(AuthCaptchaChallengeTTL),
	}
	return id, nil
}

func (m *Manager) GetCaptchaChallenge(id, ip string) (CaptchaChallenge, bool) {
	if ip == "" {
		ip = "unknown"
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pruneLocked(time.Now())
	challenge, ok := m.captchaChallenges[id]
	if !ok || challenge.IP != ip || !challenge.ExpiresAt.After(time.Now()) {
		return CaptchaChallenge{}, false
	}
	return challenge, true
}

func (m *Manager) CompleteCaptchaChallenge(id, ip string) bool {
	if ip == "" {
		ip = "unknown"
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	m.pruneLocked(now)
	challenge, ok := m.captchaChallenges[id]
	if !ok || challenge.IP != ip || challenge.Completed || !challenge.ExpiresAt.After(now) {
		return false
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return false
	}
	grant := base64.RawURLEncoding.EncodeToString(buf)
	challenge.Completed = true
	challenge.Grant = grant
	m.captchaChallenges[id] = challenge
	m.captchaGrants[grant] = id
	return true
}

func (m *Manager) CaptchaStatus(id, ip string) (grant string, completed bool, ok bool) {
	if ip == "" {
		ip = "unknown"
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pruneLocked(time.Now())
	challenge, exists := m.captchaChallenges[id]
	if !exists || challenge.IP != ip {
		return "", false, false
	}
	return challenge.Grant, challenge.Completed, true
}

func (m *Manager) ConsumeCaptchaGrant(grant, ip, username, deviceID, action string) bool {
	if grant == "" {
		return false
	}
	if ip == "" {
		ip = "unknown"
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	m.pruneLocked(now)
	id, exists := m.captchaGrants[grant]
	if !exists {
		return false
	}
	challenge, exists := m.captchaChallenges[id]
	if !exists || !challenge.Completed || !challenge.ExpiresAt.After(now) || challenge.IP != ip || challenge.AccountHash != accountFailureKey(username) || challenge.DeviceID != deviceID || challenge.Action != action {
		return false
	}
	delete(m.captchaGrants, grant)
	delete(m.captchaChallenges, id)
	return true
}

func (m *Manager) AllowChallenge(ip string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	m.pruneLocked(now)
	if ip == "" {
		ip = "unknown"
	}
	if len(m.globalChallengeRequests) >= maxGlobalChallengesMinute || len(m.challengeRequests[ip]) >= maxChallengesPerIP {
		return false
	}
	if _, exists := m.challengeRequests[ip]; !exists && len(m.challengeRequests) >= maxTrackedAuthIPs {
		return false
	}
	m.globalChallengeRequests = append(m.globalChallengeRequests, now)
	m.challengeRequests[ip] = append(m.challengeRequests[ip], now)
	return true
}

func (m *Manager) AllowExternalFetch(ip string, perMinute int) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	m.pruneLocked(now)
	if ip == "" {
		ip = "unknown"
	}
	if perMinute <= 0 {
		perMinute = 20
	}
	if len(m.globalExternalFetches) >= maxGlobalExternalFetches || len(m.externalFetchRequests[ip]) >= perMinute {
		return false
	}
	if _, exists := m.externalFetchRequests[ip]; !exists && len(m.externalFetchRequests) >= maxTrackedAuthIPs {
		return false
	}
	m.globalExternalFetches = append(m.globalExternalFetches, now)
	m.externalFetchRequests[ip] = append(m.externalFetchRequests[ip], now)
	return true
}

func (m *Manager) NewChallenge(username, deviceID string) (Challenge, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return Challenge{}, err
	}
	ch := Challenge{
		Nonce:     base64.RawURLEncoding.EncodeToString(b),
		Username:  username,
		DeviceID:  deviceID,
		ExpiresAt: time.Now().Add(ChallengeTTL),
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	m.pruneLocked(now)
	if len(m.challenges) >= maxOutstandingChallenges {
		return Challenge{}, ErrChallengeCapacity
	}
	m.challenges[ch.Nonce] = ch
	return ch, nil
}

// NewWebSocketTicket validates user authority under the ticket manager lock
// before publishing the ticket or its rate state. The callback must not
// reenter Manager. Logout commits its store transaction before taking this
// lock to purge tickets, so a late issuance cannot escape that purge.
func (m *Manager) NewWebSocketTicket(userID, deviceID, role, sessionTokenHash string, validate func() error) (string, time.Time, error) {
	if validate == nil || sessionTokenHash == "" {
		return "", time.Time{}, ErrWSTicketUnauthorized
	}
	return m.newWebSocketTicket(WebSocketTicket{
		UserID:           userID,
		DeviceID:         deviceID,
		Role:             role,
		SessionTokenHash: sessionTokenHash,
	}, validate)
}

func (m *Manager) NewMCPWebSocketTicket(userID, deviceID, role, mcpKeyID, mcpKeyHash, mcpBotID string, scopes, allowedChannels []string) (string, time.Time, error) {
	return m.newWebSocketTicket(WebSocketTicket{
		UserID:          userID,
		DeviceID:        deviceID,
		Role:            role,
		MCPKeyID:        mcpKeyID,
		MCPKeyHash:      mcpKeyHash,
		MCPBotID:        mcpBotID,
		Scopes:          append([]string(nil), scopes...),
		AllowedChannels: slices.Clone(allowedChannels),
	}, nil)
}

func (m *Manager) newWebSocketTicket(value WebSocketTicket, validate func() error) (string, time.Time, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", time.Time{}, err
	}
	ticket := base64.RawURLEncoding.EncodeToString(b)
	m.mu.Lock()
	defer m.mu.Unlock()
	if validate != nil {
		if err := validate(); err != nil {
			return "", time.Time{}, err
		}
	}
	now := time.Now()
	value.ExpiresAt = now.Add(WebSocketTicketTTL)
	m.pruneLocked(now)
	deviceID := value.DeviceID
	if last, ok := m.wsTicketIssuedAt[deviceID]; ok && now.Sub(last.at) < wsTicketDeviceInterval {
		return "", time.Time{}, ErrWSTicketRateLimited
	}
	if _, exists := m.wsTicketIssuedAt[deviceID]; !exists && len(m.wsTicketIssuedAt) >= maxTrackedWSTicketDevices {
		return "", time.Time{}, ErrWSTicketCapacity
	}
	if len(m.webSocketTickets) >= maxOutstandingWSTickets {
		return "", time.Time{}, ErrWSTicketCapacity
	}
	m.wsTicketIssuedAt[deviceID] = wsTicketIssuance{at: now, userID: value.UserID, sessionTokenHash: value.SessionTokenHash}
	m.webSocketTickets[ticket] = value
	return ticket, value.ExpiresAt, nil
}

func (m *Manager) RevokeWebSocketTicketsForMCPKey(mcpKeyID string) {
	if mcpKeyID == "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for ticket, value := range m.webSocketTickets {
		if value.MCPKeyID == mcpKeyID {
			delete(m.webSocketTickets, ticket)
		}
	}
}

// RevokeAllMCPWebSocketTickets invalidates every pending MCP/bot WebSocket ticket
// (e.g. when the built-in MCP module is disabled).
func (m *Manager) RevokeAllMCPWebSocketTickets() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for ticket, value := range m.webSocketTickets {
		if value.MCPKeyID != "" {
			delete(m.webSocketTickets, ticket)
		}
	}
}

func (m *Manager) RevokeWebSocketTicketsForUser(userID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for ticket, value := range m.webSocketTickets {
		if value.UserID == userID {
			delete(m.webSocketTickets, ticket)
		}
	}
}

func (m *Manager) RevokeWebSocketTicketsForDevice(userID, deviceID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for ticket, value := range m.webSocketTickets {
		if value.UserID == userID && value.DeviceID == deviceID {
			delete(m.webSocketTickets, ticket)
		}
	}
	delete(m.wsTicketIssuedAt, deviceID)
}

// RevokeWebSocketTicketsForSessions applies only a committed logout's
// deleted session set. Never purge a replacement login's ticket or rate state.
func (m *Manager) RevokeWebSocketTicketsForSessions(userID, deviceID string, revoked map[string]struct{}) {
	if len(revoked) == 0 {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for ticket, value := range m.webSocketTickets {
		if value.UserID == userID && value.DeviceID == deviceID && value.SessionTokenHash != "" {
			if _, ok := revoked[value.SessionTokenHash]; ok {
				delete(m.webSocketTickets, ticket)
			}
		}
	}
	if last, ok := m.wsTicketIssuedAt[deviceID]; ok && last.userID == userID && last.sessionTokenHash != "" {
		if _, ok := revoked[last.sessionTokenHash]; ok {
			delete(m.wsTicketIssuedAt, deviceID)
		}
	}
}

func (m *Manager) ConsumeWebSocketTicket(ticket string) (WebSocketTicket, bool) {
	return m.consumeWebSocketTicketAt(ticket, time.Now())
}

func (m *Manager) consumeWebSocketTicketAt(ticket string, now time.Time) (WebSocketTicket, bool) {
	if ticket == "" {
		return WebSocketTicket{}, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pruneLocked(now)
	value, ok := m.webSocketTickets[ticket]
	if !ok {
		return WebSocketTicket{}, false
	}
	delete(m.webSocketTickets, ticket)
	if !value.ExpiresAt.After(now) {
		return WebSocketTicket{}, false
	}
	return value, true
}

func (m *Manager) ConsumeChallenge(nonce string) (Challenge, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ch, ok := m.challenges[nonce]
	if !ok {
		return Challenge{}, errors.New("unknown challenge")
	}
	delete(m.challenges, nonce)
	if time.Now().After(ch.ExpiresAt) {
		return Challenge{}, errors.New("challenge expired")
	}
	return ch, nil
}

func VerifyEd25519(pubkey []byte, message []byte, sigB64 string) bool {
	if len(pubkey) != ed25519.PublicKeySize {
		return false
	}
	sig, err := base64.RawURLEncoding.DecodeString(sigB64)
	if err != nil {
		sig, err = base64.StdEncoding.DecodeString(sigB64)
		if err != nil {
			return false
		}
	}
	if len(sig) != ed25519.SignatureSize {
		return false
	}
	return ed25519.Verify(ed25519.PublicKey(pubkey), message, sig)
}

func NewToken() (raw string, hash string, err error) {
	b := make([]byte, 32)
	if _, err = rand.Read(b); err != nil {
		return "", "", err
	}
	raw = base64.RawURLEncoding.EncodeToString(b)
	return raw, HashString(raw), nil
}

// NewMCPAPIKey generates a high-entropy MCP API key ("hcmcp_<8hex>_<32b_b64url>"),
// its non-secret prefix for identification in logs/UI, and its SHA-256 hash.
func NewMCPAPIKey() (raw string, prefix string, hash string, err error) {
	prefixBytes := make([]byte, 4)
	if _, err = rand.Read(prefixBytes); err != nil {
		return "", "", "", err
	}
	secretBytes := make([]byte, 32)
	if _, err = rand.Read(secretBytes); err != nil {
		return "", "", "", err
	}
	prefix = "hcmcp_" + hex.EncodeToString(prefixBytes)
	raw = prefix + "_" + base64.RawURLEncoding.EncodeToString(secretBytes)
	return raw, prefix, HashString(raw), nil
}

// CheckMCPAuthFailureLimit enforces per-IP rate limits on failed MCP key attempts.
// Deliberately avoids any global unauthenticated failure lockout so distributed
// invalid-key probes from attacker IPs cannot DoS valid MCP keys on other IPs.
func (m *Manager) CheckMCPAuthFailureLimit(ip string) bool {
	if ip == "" {
		ip = "unknown"
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pruneLocked(time.Now())
	return len(m.mcpAuthFailures[ip]) < maxMCPAuthFailuresPerIP
}

// RecordMCPAuthFailure records an invalid MCP API key attempt for per-IP rate limiting.
func (m *Manager) RecordMCPAuthFailure(ip string) {
	if ip == "" {
		ip = "unknown"
	}
	now := time.Now()
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pruneLocked(now)
	if _, exists := m.mcpAuthFailures[ip]; exists {
		m.mcpAuthFailures[ip] = append(m.mcpAuthFailures[ip], now)
		return
	}
	if len(m.mcpAuthFailures) >= maxTrackedAuthIPs {
		// Evict the IP with the oldest most-recent failure so new sources remain bounded without global DoS.
		var oldestIP string
		var oldestTime time.Time
		for candIP, times := range m.mcpAuthFailures {
			if len(times) == 0 {
				oldestIP = candIP
				break
			}
			last := times[len(times)-1]
			if oldestIP == "" || last.Before(oldestTime) {
				oldestIP = candIP
				oldestTime = last
			}
		}
		if oldestIP != "" {
			delete(m.mcpAuthFailures, oldestIP)
		}
	}
	m.mcpAuthFailures[ip] = []time.Time{now}
}

// AllowMCPRequest enforces per-(IP, keyPrefix) and global request throughput limits for MCP.
func (m *Manager) AllowMCPRequest(ip, keyPrefix string) bool {
	if ip == "" {
		ip = "unknown"
	}
	if keyPrefix == "" {
		keyPrefix = "anon"
	}
	bucket := ip + "\x00" + keyPrefix
	now := time.Now()
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pruneLocked(now)
	if len(m.globalMCPRequests) >= maxMCPGlobalRequests || len(m.mcpRequests[bucket]) >= maxMCPRequestsPerKey {
		return false
	}
	if _, exists := m.mcpRequests[bucket]; !exists && len(m.mcpRequests) >= maxTrackedAuthIPs*2 {
		return false
	}
	m.globalMCPRequests = append(m.globalMCPRequests, now)
	m.mcpRequests[bucket] = append(m.mcpRequests[bucket], now)
	return true
}

func NewInviteCode() (code string, hash string, err error) {
	const alphabet = "23456789ABCDEFGHJKLMNPQRSTUVWXYZ"
	part := func(n int) (string, error) {
		var sb strings.Builder
		for i := 0; i < n; i++ {
			idx, err := rand.Int(rand.Reader, big.NewInt(int64(len(alphabet))))
			if err != nil {
				return "", err
			}
			sb.WriteByte(alphabet[idx.Int64()])
		}
		return sb.String(), nil
	}
	p1, err := part(4)
	if err != nil {
		return "", "", err
	}
	p2, err := part(4)
	if err != nil {
		return "", "", err
	}
	code = fmt.Sprintf("HC-%s-%s", p1, p2)
	return code, HashString(code), nil
}

func HashString(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func ConstantTimeEqual(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

func ClientIP(r *http.Request) string {
	// The public deployment exposes the API only through Caddy. Caddy appends
	// the socket peer address to X-Forwarded-For, so the rightmost valid entry
	// is the client address; never trust the leftmost client-supplied value.
	if forwarded := r.Header.Get("X-Forwarded-For"); forwarded != "" {
		parts := strings.Split(forwarded, ",")
		for i := len(parts) - 1; i >= 0; i-- {
			candidate := strings.TrimSpace(parts[i])
			if host, _, err := net.SplitHostPort(candidate); err == nil {
				candidate = host
			}
			candidate = strings.Trim(candidate, "[]")
			if ip := net.ParseIP(candidate); ip != nil {
				return ip.String()
			}
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil {
		if ip := net.ParseIP(host); ip != nil {
			return ip.String()
		}
	}
	if ip := net.ParseIP(strings.Trim(r.RemoteAddr, "[]")); ip != nil {
		return ip.String()
	}
	return "unknown"
}
