package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/coder/websocket"
	"hypercord/server/internal/mcp"
	"hypercord/server/internal/store"
)

func TestMessagePinAuthorityTransportParity(t *testing.T) {
	srv, h := newTestServer(t, 10)
	adminToken := createTestSession(t, srv, "pin-admin", "admin")
	memberToken := createTestSession(t, srv, "pin-member", "member")
	admin, err := srv.store.GetUserByUsername("pin-admin")
	if err != nil {
		t.Fatal(err)
	}
	member, err := srv.store.GetUserByUsername("pin-member")
	if err != nil {
		t.Fatal(err)
	}
	_, key, err := srv.mcp.CreateMCPKeyForUser(admin.UserID, member.UserID, "pin-fixture", []string{mcp.ScopeChatWrite}, "", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, readKey, err := srv.mcp.CreateMCPKeyForUser(admin.UserID, member.UserID, "pin-read-fixture", []string{mcp.ScopeChatRead}, "", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	const id = "pin-fixture-message"
	if _, _, err := srv.store.InsertMessageForUser(store.Message{MessageID: id, ChannelID: "general", SenderUserID: admin.UserID, SenderDeviceID: "fixture-device", KeyEpoch: 1, Ciphertext: "fixture", Nonce: "fixture", CreatedAt: 1}, "admin"); err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(h)
	defer ts.Close()
	client := &http.Client{Timeout: 5 * time.Second}
	conn := dialTestWS(t, ts.URL, memberToken)
	defer conn.CloseNow()
	call := func(method, path, token string, body any) (int, map[string]any) {
		t.Helper()
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequest(method, ts.URL+path, bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var out map[string]any
		if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
		return res.StatusCode, out
	}
	grant := func(allowed bool) {
		t.Helper()
		status, _ := call(http.MethodPatch, "/api/admin/users/"+member.UserID+"/permissions", adminToken, map[string]any{"permissions": map[string]bool{"can_pin_messages": allowed}})
		if status != http.StatusOK {
			t.Fatalf("permission update failed: %d", status)
		}
	}
	check := func(want bool) {
		t.Helper()
		msg, err := srv.store.GetMessageByID(id)
		if err != nil || msg.Pinned != want {
			t.Fatalf("persisted pin=%v, want %v, err=%v", msg.Pinned, want, err)
		}
	}
	pinMCP := func(token string, pinned, wantSuccess bool) {
		t.Helper()
		status, out := call(http.MethodPost, "/mcp", token, map[string]any{
			"jsonrpc": "2.0", "id": 1, "method": "tools/call",
			"params": map[string]any{"name": "chat_pin_message", "arguments": map[string]any{"message_id": id, "pinned": pinned}},
		})
		result, _ := out["result"].(map[string]any)
		success := status == http.StatusOK && out["error"] == nil && result != nil && result["isError"] != true
		if success != wantSuccess {
			t.Fatalf("MCP pin success=%v want %v", success, wantSuccess)
		}
	}
	pinWS := func(pinned, wantEvent bool) {
		t.Helper()
		// A correlated pong on the same connection is a deterministic barrier:
		// the prior pin operation was processed without relying on sleeps.
		sendWSEvent(t, conn, "msg.pin", map[string]any{"message_id": id, "pinned": pinned})
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		raw := []byte(`{"t":"ping","id":"pin-barrier"}`)
		if err := conn.Write(ctx, websocket.MessageText, raw); err != nil {
			t.Fatal(err)
		}
		seen := false
		for {
			_, raw, err := conn.Read(ctx)
			if err != nil {
				t.Fatal(err)
			}
			var ev struct {
				Type    string         `json:"t"`
				ID      string         `json:"id"`
				Payload map[string]any `json:"payload"`
			}
			if err := json.Unmarshal(raw, &ev); err != nil {
				t.Fatal(err)
			}
			if ev.Type == "msg.pin" && ev.Payload["message_id"] == id && ev.Payload["pinned"] == pinned {
				seen = true
			}
			if ev.Type == "pong" && ev.ID == "pin-barrier" {
				break
			}
		}
		if seen != wantEvent {
			t.Fatalf("WS pin event=%v want %v", seen, wantEvent)
		}
	}
	pinWS(true, true)
	check(true)
	pinWS(false, true)
	check(false)
	grant(false)
	pinWS(true, false)
	check(false)
	pinMCP(key, true, false)
	check(false)
	grant(true)
	pinMCP(readKey, true, false)
	check(false)
	pinMCP(key, true, true)
	check(true)
	// Consume the MCP broadcast before testing subsequent WS event barriers.
	_ = readWSEvent(t, conn, "msg.pin", 5*time.Second)
	grant(false)
	pinWS(false, false)
	check(true)
	pinMCP(key, false, false)
	check(true)
	grant(true)
	pinWS(false, true)
	check(false)
}
