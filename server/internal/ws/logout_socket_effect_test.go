package ws

import (
	"testing"

	"hypercord/server/internal/store"
)

// Rejected selection must never touch a socket. Nil Conn makes any
// unexpected Close immediately fail, without mocking connection behavior.
func TestDisconnectRevokedSessionsScope(t *testing.T) {
	for _, tc := range []struct {
		name, user, device, hash, mcp string
		revoked                       map[string]struct{}
	}{
		{name: "empty set", user: "u", device: "d", hash: "old"},
		{name: "replacement", user: "u", device: "d", hash: "new", revoked: map[string]struct{}{"old": {}}},
		{name: "other account", user: "other", device: "d", hash: "old", revoked: map[string]struct{}{"old": {}}},
		{name: "other device", user: "u", device: "other", hash: "old", revoked: map[string]struct{}{"old": {}}},
		{name: "unbound", user: "u", device: "d", revoked: map[string]struct{}{"": {}, "old": {}}},
		{name: "MCP", user: "u", device: "d", hash: "old", mcp: "key", revoked: map[string]struct{}{"old": {}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := &Hub{clients: map[string]*Client{}}
			c := &Client{UserID: tc.user, DeviceID: tc.device, sessionTokenHash: tc.hash, MCPKeyID: tc.mcp}
			h.clients[tc.device] = c
			h.DisconnectRevokedSessions("u", "d", tc.revoked)
			if h.clients[tc.device] != c {
				t.Fatal("unrelated connection removed")
			}
		})
	}
}

func TestDisconnectRevokedSessionsDoesNotInferRevocationFromStoreError(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	c := &Client{UserID: "u", DeviceID: "d", sessionTokenHash: "replacement"}
	h := &Hub{store: st, clients: map[string]*Client{"d": c}}
	// A closed store produces an infrastructure error, not ErrNotFound.
	// Nil Conn deliberately detects an unexpected attempt to close.
	h.DisconnectRevokedSessions("u", "d", map[string]struct{}{"old": {}})
	if h.clients["d"] != c {
		t.Fatal("connection removed on inconclusive store error")
	}
}
