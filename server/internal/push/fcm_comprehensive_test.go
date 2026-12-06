package push

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func writeTempServiceAccount(t *testing.T, tokenURI string) string {
	t.Helper()
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("rsa.GenerateKey: %v", err)
	}
	pkcs8, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		t.Fatalf("MarshalPKCS8PrivateKey: %v", err)
	}
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8})
	sa := map[string]string{
		"project_id":   "hypercord-test-proj",
		"client_email": "fcm@hypercord-test-proj.iam.gserviceaccount.com",
		"private_key":  string(pemBytes),
		"token_uri":    tokenURI,
	}
	raw, _ := json.Marshal(sa)
	p := filepath.Join(t.TempDir(), "sa.json")
	if err := os.WriteFile(p, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestFCMNewSenderOAuthCachingAndPayloads(t *testing.T) {
	// Empty path returns nil sender cleanly.
	sNil, err := NewSender("", nil)
	if err != nil || sNil != nil {
		t.Fatalf("expected nil sender for empty path, got s=%v err=%v", sNil, err)
	}
	// Invalid PEM rejected.
	badPath := filepath.Join(t.TempDir(), "bad.json")
	_ = os.WriteFile(badPath, []byte(`{"project_id":"p","client_email":"e","private_key":"not-pem"}`), 0o600)
	if _, err := NewSender(badPath, nil); err == nil {
		t.Fatal("expected invalid PEM to fail NewSender")
	}

	var oauthCalls atomic.Int32
	var lastMsg map[string]any
	var fcmStatus atomic.Int32
	fcmStatus.Store(http.StatusOK)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/token":
			oauthCalls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"access_token":"tok-abc-123","expires_in":3600}`))
		case strings.HasSuffix(r.URL.Path, "/messages:send"):
			if r.Header.Get("Authorization") != "Bearer tok-abc-123" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			var payload map[string]any
			_ = json.NewDecoder(r.Body).Decode(&payload)
			lastMsg, _ = payload["message"].(map[string]any)
			st := int(fcmStatus.Load())
			w.WriteHeader(st)
			if st >= 400 {
				_, _ = w.Write([]byte(`{"error":{"status":"UNREGISTERED"}}`))
			} else {
				_, _ = w.Write([]byte(`{"name":"projects/hypercord-test-proj/messages/1"}`))
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	saPath := writeTempServiceAccount(t, srv.URL+"/token")
	sender, err := NewSender(saPath, nil)
	if err != nil {
		t.Fatalf("NewSender valid SA: %v", err)
	}
	sender.endpointBase = srv.URL

	// 1. Message push includes notification + data.
	if err := sender.Send(context.Background(), "fcm-tok-1", "HyperCord", "New encrypted message", "message"); err != nil {
		t.Fatalf("Send message: %v", err)
	}
	if _, hasNotif := lastMsg["notification"]; !hasNotif {
		t.Fatalf("expected notification block for message push, got %v", lastMsg)
	}

	// 2. Call push MUST be data-only (no top-level notification block) so Android invokes onMessageReceived in background!
	if err := sender.Send(context.Background(), "fcm-tok-1", "Incoming Call", "Alice is calling", "call"); err != nil {
		t.Fatalf("Send call: %v", err)
	}
	if _, hasNotif := lastMsg["notification"]; hasNotif {
		t.Fatalf("call push must be data-only so Android CallNotificationService fires when backgrounded, got %v", lastMsg)
	}
	if dataMap, _ := lastMsg["data"].(map[string]any); dataMap["kind"] != "call" {
		t.Fatalf("expected data.kind=call, got %v", dataMap)
	}

	// OAuth token MUST be cached across both Send calls.
	if got := oauthCalls.Load(); got != 1 {
		t.Fatalf("expected 1 cached OAuth call, got %d", got)
	}

	// 3. FCM HTTP error (e.g., 404 UNREGISTERED) returns error.
	fcmStatus.Store(http.StatusNotFound)
	if err := sender.Send(context.Background(), "fcm-tok-dead", "Hi", "Body", "message"); err == nil || !strings.Contains(err.Error(), "404") {
		t.Fatalf("expected 404 error from FCM, got %v", err)
	}

	// 4. Empty access_token response fails closed.
	badOAuth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"access_token":"","expires_in":0}`))
	}))
	defer badOAuth.Close()
	sender2, err := NewSender(writeTempServiceAccount(t, badOAuth.URL), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := sender2.Send(context.Background(), "tok", "t", "b", "message"); err == nil {
		t.Fatal("expected empty OAuth access_token to fail")
	}
}
