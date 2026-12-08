package mcp

import (
	"testing"
	"time"

	"hypercord/server/internal/auth"
)

func TestCurrentWebSocketGrantIgnoresOnlyTicketDeadline(t *testing.T) {
	env := newTestEnv(t, nil)
	createUser(t, env.store, "owner", "owner", "admin")
	_, raw, err := env.srv.CreateMCPKeyForUser("owner", "owner", "live-fixture", []string{ScopeChatRead}, "", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	actor, err := env.srv.AuthenticateKey(raw)
	if err != nil {
		t.Fatal(err)
	}
	ticket := auth.WebSocketTicket{
		UserID: actor.UserID, DeviceID: actor.DeviceID, Role: actor.Role,
		MCPKeyID: actor.KeyID, MCPKeyHash: actor.keyHash, Scopes: []string{ScopeChatRead},
		ExpiresAt: time.Now().Add(-time.Second),
	}
	if _, _, err := env.srv.RedeemWebSocketGrant(ticket); err == nil {
		t.Fatal("expired ticket redeemed")
	}
	scopes, channels, err := env.srv.CurrentWebSocketGrant(ticket)
	if err != nil || len(scopes) != 1 || scopes[0] != ScopeChatRead || channels != nil {
		t.Fatalf("current grant invalid: %v %v %v", scopes, channels, err)
	}
	if err := env.store.RevokeMCPAPIKey(actor.KeyID, time.Now().Unix()); err != nil {
		t.Fatal(err)
	}
	if _, _, err := env.srv.CurrentWebSocketGrant(ticket); err == nil {
		t.Fatal("revoked credential accepted")
	}
}
