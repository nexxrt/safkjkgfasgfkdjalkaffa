package auth

import (
	"errors"
	"testing"
	"time"
)

func TestLogoutTicketRevocationScope(t *testing.T) {
	m := NewManager()
	now := time.Now()
	// Deterministic ticket state at the post-commit effect boundary.
	m.webSocketTickets["old"] = WebSocketTicket{UserID: "u", DeviceID: "d", SessionTokenHash: "old", ExpiresAt: now.Add(time.Minute)}
	m.webSocketTickets["second"] = WebSocketTicket{UserID: "u", DeviceID: "d", SessionTokenHash: "second", ExpiresAt: now.Add(time.Minute)}
	m.webSocketTickets["new"] = WebSocketTicket{UserID: "u", DeviceID: "d", SessionTokenHash: "new", ExpiresAt: now.Add(time.Minute)}
	m.webSocketTickets["other-device"] = WebSocketTicket{UserID: "u", DeviceID: "other", SessionTokenHash: "old", ExpiresAt: now.Add(time.Minute)}
	m.webSocketTickets["other-user"] = WebSocketTicket{UserID: "other", DeviceID: "d", SessionTokenHash: "old", ExpiresAt: now.Add(time.Minute)}
	m.webSocketTickets["mcp"] = WebSocketTicket{UserID: "u", DeviceID: "d", MCPKeyID: "key", ExpiresAt: now.Add(time.Minute)}
	m.wsTicketIssuedAt["d"] = wsTicketIssuance{at: now, userID: "u", sessionTokenHash: "new"}

	m.RevokeWebSocketTicketsForSessions("u", "d", nil)
	if len(m.webSocketTickets) != 6 {
		t.Fatal("empty scope removed tickets")
	}
	revoked := map[string]struct{}{"old": {}, "second": {}}
	m.RevokeWebSocketTicketsForSessions("u", "d", revoked)
	m.RevokeWebSocketTicketsForSessions("u", "d", revoked)
	for _, id := range []string{"old", "second"} {
		if _, ok := m.ConsumeWebSocketTicket(id); ok {
			t.Errorf("%s survived", id)
		}
	}
	for _, id := range []string{"new", "other-device", "other-user", "mcp"} {
		if _, ok := m.ConsumeWebSocketTicket(id); !ok {
			t.Errorf("%s removed", id)
		}
	}
	if last, ok := m.wsTicketIssuedAt["d"]; !ok || last.sessionTokenHash != "new" || !last.at.Equal(now) {
		t.Fatal("replacement issuance state removed")
	}
	if _, _, err := m.NewWebSocketTicket("u", "d", "member", "new", func() error { return nil }); !errors.Is(err, ErrWSTicketRateLimited) {
		t.Fatalf("replacement rate limit cleared: %v", err)
	}
	m.wsTicketIssuedAt["d"] = wsTicketIssuance{at: now, userID: "u", sessionTokenHash: "old"}
	m.RevokeWebSocketTicketsForSessions("u", "d", revoked)
	if _, _, err := m.NewWebSocketTicket("u", "d", "member", "next", func() error { return nil }); err != nil {
		t.Fatalf("revoked issuance state not cleared: %v", err)
	}
}
