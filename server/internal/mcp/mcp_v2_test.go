package mcp

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"hypercord/server/internal/auth"
	"hypercord/server/internal/config"
	"hypercord/server/internal/e2ee"
	"hypercord/server/internal/store"
	"hypercord/server/internal/ws"
)

func setupMCPV2TestServer(t *testing.T) (*Server, *store.Store, string) {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	am := auth.NewManager()
	hub := ws.NewHub(st, nil)
	cfg := config.Config{MCPEnabled: true, MaxUsers: 10, MaxBots: 10}
	srv := NewServer(cfg, st, am, hub, nil, nil)

	adminID := "u-admin-v2"
	priv, _ := ecdh.X25519().GenerateKey(rand.Reader)
	u := store.User{
		UserID:         adminID,
		Username:       "alice",
		DisplayName:    "Alice",
		Role:           "admin",
		KdfSalt:        "0123456789abcdef0123456789abcdef",
		AuthPubkey:     make([]byte, 32),
		IdentityPubkey: priv.PublicKey().Bytes(),
		EncKeyBundle:   "{}",
		BundleVersion:  2,
		CreatedAt:      100,
	}
	d := store.Device{DeviceID: "dev-alice", UserID: adminID, DeviceName: "Web", CreatedAt: 100, LastSeenAt: 100}
	if err := st.CreateUserByAdmin(10, u, d, nil); err != nil {
		t.Fatal(err)
	}
	return srv, st, adminID
}

func TestLeakedCompositeKeyRejectedFailClosed(t *testing.T) {
	srv, _, _ := setupMCPV2TestServer(t)

	seed := make([]byte, 32)
	_, _ = rand.Read(seed)
	leaked := "hcmcp2_deadbeef_secretauthpart." + base64.RawURLEncoding.EncodeToString(seed)

	req := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewBufferString(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	req.Header.Set("Authorization", "Bearer "+leaked)
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()
	srv.ServeHTTP(rr, req)

	if rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 Bad Request for leaked hcmcp2_ key, got %d: %s", rr.Code, rr.Body.String())
	}
	if strings.Contains(rr.Body.String(), "secretauthpart") || strings.Contains(rr.Body.String(), base64.RawURLEncoding.EncodeToString(seed)) {
		t.Fatalf("response must never echo secret material: %s", rr.Body.String())
	}
}

func TestMCPKeyScopedE2EEWhoamiChannelNameAndRevocation(t *testing.T) {
	srv, st, adminID := setupMCPV2TestServer(t)

	// Create a named channel
	if err := st.CreateChannelWithACL(store.Channel{
		ChannelID: "ch-kblog", Name: "kanban-log", CreatedBy: adminID, CreatedAt: 101,
	}); err != nil {
		t.Fatal(err)
	}

	// Browser-generated X25519 pair for an MCP key (never exposes user's personal identity_privkey)
	keyPriv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	keyPubB64 := base64.RawURLEncoding.EncodeToString(keyPriv.PublicKey().Bytes())

	k, rawKey, err := srv.CreateMCPKeyForUserWithE2EE(
		adminID, adminID, "cursor-chat-key",
		[]string{ScopeChatRead, ScopeChatWrite, ScopeKanbanWrite}, "",
		[]string{"ch-kblog"}, 0, keyPubB64,
	)
	if err != nil {
		t.Fatalf("CreateMCPKeyForUserWithE2EE: %v", err)
	}

	// Seal 2 epochs of room keys strictly to this MCP key's pubkey
	rk1 := make([]byte, 32)
	rk2 := make([]byte, 32)
	_, _ = rand.Read(rk1)
	_, _ = rand.Read(rk2)
	sealed1, _ := e2ee.SealRoomKey(rk1, keyPriv.PublicKey().Bytes())
	sealed2, _ := e2ee.SealRoomKey(rk2, keyPriv.PublicKey().Bytes())
	if err := st.SaveMCPKeyRoomKeys(k.KeyID, []store.RoomKey{
		{Epoch: 1, UserID: k.KeyID, EncryptedRoomKey: sealed1, GrantedBy: adminID, CreatedAt: 102},
		{Epoch: 2, UserID: k.KeyID, EncryptedRoomKey: sealed2, GrantedBy: adminID, CreatedAt: 103},
	}); err != nil {
		t.Fatalf("SaveMCPKeyRoomKeys: %v", err)
	}

	actor, err := srv.AuthenticateKey(rawKey)
	if err != nil {
		t.Fatalf("AuthenticateKey: %v", err)
	}

	// 1) Streamable HTTP 2025-03-26 protocol negotiation
	initResp := srv.HandleRPC(context.Background(), actor, Request{
		JSONRPC: "2.0",
		ID:      json.RawMessage("1"),
		Method:  "initialize",
		Params:  json.RawMessage(`{"protocolVersion":"2025-03-26"}`),
	}, "127.0.0.1")
	if initResp.Result.(map[string]any)["protocolVersion"] != ProtocolVersionStreamable {
		t.Fatalf("expected negotiated protocolVersion %s, got %+v", ProtocolVersionStreamable, initResp.Result)
	}

	// 2) mcp_whoami returns epochs & key_scope = "mcp_key"
	whoResp := srv.HandleRPC(context.Background(), actor, Request{
		JSONRPC: "2.0",
		ID:      json.RawMessage("2"),
		Method:  "tools/call",
		Params:  json.RawMessage(`{"name":"mcp_whoami","arguments":{}}`),
	}, "127.0.0.1")
	text := whoResp.Result.(map[string]any)["content"].([]map[string]any)[0]["text"].(string)
	if !strings.Contains(text, `"e2ee_ready": true`) || !strings.Contains(text, `"latest_epoch": 2`) || !strings.Contains(text, `"mcp_key"`) {
		t.Fatalf("unexpected mcp_whoami payload: %s", text)
	}

	// 3) Send message using #channel-name instead of channel_id
	ct, nonce, err := e2ee.EncryptMessage(rk2, "msg-named-1", actor.DeviceID, 2, map[string]any{"text": "Hello via #kanban-log"})
	if err != nil {
		t.Fatal(err)
	}
	sendParams, _ := json.Marshal(map[string]any{
		"name": "chat_send_message",
		"arguments": map[string]any{
			"message_id": "msg-named-1",
			"channel":    "#kanban-log",
			"key_epoch":  2,
			"ciphertext": ct,
			"nonce":      nonce,
		},
	})
	sendResp := srv.HandleRPC(context.Background(), actor, Request{
		JSONRPC: "2.0", ID: json.RawMessage("3"), Method: "tools/call", Params: sendParams,
	}, "127.0.0.1")
	sendText := sendResp.Result.(map[string]any)["content"].([]map[string]any)[0]["text"].(string)
	if !strings.Contains(sendText, `"channel_id": "ch-kblog"`) {
		t.Fatalf("expected #kanban-log to resolve to ch-kblog, got: %s", sendText)
	}

	// 4) Create kanban task using @username assignee resolution
	kanbanResp := srv.HandleRPC(context.Background(), actor, Request{
		JSONRPC: "2.0", ID: json.RawMessage("4"), Method: "tools/call",
		Params: json.RawMessage(`{"name":"kanban_create_task","arguments":{"title":"Assigned via @alice","assignee":"@alice"}}`),
	}, "127.0.0.1")
	kanbanText := kanbanResp.Result.(map[string]any)["content"].([]map[string]any)[0]["text"].(string)
	if !strings.Contains(kanbanText, `"assignee_id": "u-admin-v2"`) {
		t.Fatalf("expected @alice to resolve to u-admin-v2, got: %s", kanbanText)
	}

	// 5) ws_create_ticket issues single-use ticket for event-driven bot
	wsResp := srv.HandleRPC(context.Background(), actor, Request{
		JSONRPC: "2.0", ID: json.RawMessage("5"), Method: "tools/call",
		Params: json.RawMessage(`{"name":"ws_create_ticket","arguments":{}}`),
	}, "127.0.0.1")
	wsText := wsResp.Result.(map[string]any)["content"].([]map[string]any)[0]["text"].(string)
	if !strings.Contains(wsText, `"ws_path": "/ws?ticket=`) {
		t.Fatalf("expected ws ticket response, got: %s", wsText)
	}

	// 6) Revoking the key deletes mcp_key_room_keys immediately
	if err := st.RevokeMCPAPIKey(k.KeyID, 200); err != nil {
		t.Fatal(err)
	}
	remaining, err := st.GetMCPKeyRoomKeys(k.KeyID)
	if err != nil || len(remaining) != 0 {
		t.Fatalf("expected mcp_key_room_keys purged on revocation, got %d (err=%v)", len(remaining), err)
	}
}
