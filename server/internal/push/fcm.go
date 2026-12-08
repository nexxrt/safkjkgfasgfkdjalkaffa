package push

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

type serviceAccount struct {
	ProjectID   string `json:"project_id"`
	PrivateKey  string `json:"private_key"`
	ClientEmail string `json:"client_email"`
	TokenURI    string `json:"token_uri"`
}

// Sender sends push notifications via Firebase Cloud Messaging HTTP v1 API.
type Sender struct {
	sa           serviceAccount
	rsaKey       *rsa.PrivateKey
	client       *http.Client
	log          *slog.Logger
	endpointBase string

	mu          sync.Mutex
	refreshMu   sync.Mutex
	accessToken string
	expiresAt   time.Time
}

// NewSender loads a Firebase service account JSON file. Returns nil if path is empty.
func NewSender(credentialsFile string, log *slog.Logger) (*Sender, error) {
	if strings.TrimSpace(credentialsFile) == "" {
		return nil, nil
	}
	raw, err := os.ReadFile(credentialsFile)
	if err != nil {
		return nil, err
	}
	var sa serviceAccount
	if err := json.Unmarshal(raw, &sa); err != nil {
		return nil, fmt.Errorf("parse service account: %w", err)
	}
	if sa.ProjectID == "" || sa.ClientEmail == "" || sa.PrivateKey == "" {
		return nil, fmt.Errorf("invalid service account JSON")
	}
	if sa.TokenURI == "" {
		sa.TokenURI = "https://oauth2.googleapis.com/token"
	}
	block, _ := pem.Decode([]byte(sa.PrivateKey))
	if block == nil {
		return nil, fmt.Errorf("failed to decode private key PEM")
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("parse pkcs8 key: %w", err)
	}
	rsaKey, ok := parsed.(*rsa.PrivateKey)
	if !ok {
		return nil, fmt.Errorf("private key is not RSA")
	}
	return &Sender{
		sa:           sa,
		rsaKey:       rsaKey,
		client:       &http.Client{Timeout: 10 * time.Second},
		log:          log,
		endpointBase: "https://fcm.googleapis.com",
	}, nil
}

func (s *Sender) getAccessToken(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	s.mu.Lock()
	if s.accessToken != "" && time.Now().Add(60*time.Second).Before(s.expiresAt) {
		tok := s.accessToken
		s.mu.Unlock()
		return tok, nil
	}
	s.mu.Unlock()

	s.refreshMu.Lock()
	defer s.refreshMu.Unlock()

	s.mu.Lock()
	if s.accessToken != "" && time.Now().Add(60*time.Second).Before(s.expiresAt) {
		tok := s.accessToken
		s.mu.Unlock()
		return tok, nil
	}
	s.mu.Unlock()

	now := time.Now().Unix()
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`))
	claimsBytes, _ := json.Marshal(map[string]any{
		"iss":   s.sa.ClientEmail,
		"scope": "https://www.googleapis.com/auth/firebase.messaging",
		"aud":   s.sa.TokenURI,
		"iat":   now,
		"exp":   now + 3600,
	})
	claims := base64.RawURLEncoding.EncodeToString(claimsBytes)
	signingInput := header + "." + claims

	sum := sha256.Sum256([]byte(signingInput))
	sig, err := rsa.SignPKCS1v15(rand.Reader, s.rsaKey, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	assertion := signingInput + "." + base64.RawURLEncoding.EncodeToString(sig)

	form := url.Values{}
	form.Set("grant_type", "urn:ietf:params:oauth:grant-type:jwt-bearer")
	form.Set("assertion", assertion)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.sa.TokenURI, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := s.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, 64*1024+1))
	if readErr != nil || len(body) > 64*1024 {
		return "", errors.New("FCM token response exceeded the size limit")
	}
	if resp.StatusCode >= 400 {
		return "", fmt.Errorf("oauth token HTTP %d: %s", resp.StatusCode, string(body))
	}
	var tokResp struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int64  `json:"expires_in"`
	}
	if err := json.Unmarshal(body, &tokResp); err != nil {
		return "", err
	}
	if strings.TrimSpace(tokResp.AccessToken) == "" || tokResp.ExpiresIn <= 0 {
		return "", errors.New("invalid oauth token response: empty access_token or non-positive expires_in")
	}
	s.mu.Lock()
	s.accessToken = tokResp.AccessToken
	s.expiresAt = time.Now().Add(time.Duration(tokResp.ExpiresIn) * time.Second)
	s.mu.Unlock()
	return tokResp.AccessToken, nil
}

// Send sends an FCM payload to a device token.
// For incoming calls ("call"), it sends a high-priority data-only message so Android always invokes
// HyperCordFirebaseService.onMessageReceived (even when backgrounded) to raise CallNotificationService.
func (s *Sender) Send(ctx context.Context, fcmToken, title, body, kind string) error {
	if s == nil || fcmToken == "" {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	tok, err := s.getAccessToken(ctx)
	if err != nil {
		return err
	}
	msg := map[string]any{
		"token": fcmToken,
		"data": map[string]string{
			"title": title,
			"body":  body,
			"kind":  kind,
		},
	}
	if kind == "call" {
		msg["android"] = map[string]any{
			"priority": "HIGH",
			"ttl":      "45s",
		}
	} else {
		msg["notification"] = map[string]string{
			"title": title,
			"body":  body,
		}
		msg["android"] = map[string]any{
			"priority": "HIGH",
			"ttl":      "60s",
			"notification": map[string]any{
				"channel_id":              "hypercord_messages",
				"sound":                   "default",
				"default_vibrate_timings": true,
				"notification_priority":   "PRIORITY_MAX",
				"visibility":              "PUBLIC",
			},
		}
	}
	payload := map[string]any{"message": msg}
	raw, _ := json.Marshal(payload)
	base := strings.TrimRight(s.endpointBase, "/")
	if base == "" {
		base = "https://fcm.googleapis.com"
	}
	endpoint := fmt.Sprintf("%s/v1/projects/%s/messages:send", base, s.sa.ProjectID)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		rb, readErr := io.ReadAll(io.LimitReader(resp.Body, 16*1024+1))
		if readErr != nil {
			return fmt.Errorf("fcm HTTP %d (failed to read bounded error response)", resp.StatusCode)
		}
		if len(rb) > 16*1024 {
			rb = rb[:16*1024]
		}
		return fmt.Errorf("fcm HTTP %d: %s", resp.StatusCode, string(rb))
	}
	return nil
}
