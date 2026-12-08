package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"hypercord/server/internal/auth"
)

// Split the real committed store operation and its production ticket effect
// to force the ordering, without adding a test hook to the application.
func TestLogoutTicketEffectPreservesNewSession(t *testing.T) {
	srv, router := newTestServer(t, 2)
	token := createTestSession(t, srv, "logout-ticket-effect", "member")
	userID, deviceID, err := srv.store.ValidateSession(auth.HashString(token), time.Now().Unix())
	if err != nil {
		t.Fatal(err)
	}
	secondToken, secondHash, err := auth.NewToken()
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.store.CreateSession(secondHash, userID, deviceID, time.Now().Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}

	ts := httptest.NewServer(router)
	defer ts.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	issue := func(credential string) string {
		t.Helper()
		// Respect the real per-device rate limit while awaiting admission.
		ticker := time.NewTicker(25 * time.Millisecond)
		defer ticker.Stop()
		for {
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, ts.URL+"/api/ws-ticket", nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Authorization", "Bearer "+credential)
			res, err := ts.Client().Do(req)
			if err != nil {
				t.Fatal(err)
			}
			if res.StatusCode == http.StatusCreated {
				var value struct {
					Ticket string `json:"ticket"`
				}
				err := json.NewDecoder(res.Body).Decode(&value)
				res.Body.Close()
				if err != nil || value.Ticket == "" {
					t.Fatalf("invalid ticket: %v", err)
				}
				return value.Ticket
			}
			res.Body.Close()
			if res.StatusCode != http.StatusTooManyRequests {
				t.Fatalf("issue ticket: %d", res.StatusCode)
			}
			select {
			case <-ticker.C:
			case <-ctx.Done():
				t.Fatal("ticket rate limit did not expire")
			}
		}
	}
	oldTicket := issue(token)
	secondTicket := issue(secondToken)
	revoked, err := srv.store.RevokeDeviceSessionsForSession(auth.HashString(token), userID, deviceID, time.Now().Unix())
	if err != nil || len(revoked) != 2 {
		t.Fatalf("revoke: count=%d err=%v", len(revoked), err)
	}

	newToken, newHash, err := auth.NewToken()
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.store.CreateSession(newHash, userID, deviceID, time.Now().Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	replacementTicket := issue(newToken)
	// Apply the delayed ticket effect after the replacement ticket exists.
	srv.revokeLogoutTickets(userID, deviceID, revoked)
	for _, ticket := range []string{oldTicket, secondTicket} {
		if _, ok := srv.auth.ConsumeWebSocketTicket(ticket); ok {
			t.Error("revoked session ticket survived")
		}
	}
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(ts.URL, "http")+"/ws?ticket="+url.QueryEscape(replacementTicket), &websocket.DialOptions{HTTPHeader: http.Header{"Origin": []string{ts.URL}}})
	if err != nil {
		t.Fatalf("replacement ticket rejected: %v", err)
	}
	defer conn.CloseNow()
	readWSEvent(t, conn, "voice.snapshot", 3*time.Second)
}
