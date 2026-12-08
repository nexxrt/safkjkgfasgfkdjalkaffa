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

func TestMessageEditAuthorityTransportParity(t *testing.T) {
	srv, h := newTestServer(t, 10)
	adminToken := createTestSession(t, srv, "edit-admin", "admin")
	memberToken := createTestSession(t, srv, "edit-member", "member")
	admin, err := srv.store.GetUserByUsername("edit-admin")
	if err != nil {
		t.Fatal(err)
	}
	member, err := srv.store.GetUserByUsername("edit-member")
	if err != nil {
		t.Fatal(err)
	}
	_, key, err := srv.mcp.CreateMCPKeyForUser(admin.UserID, member.UserID, "edit-fixture", []string{mcp.ScopeChatWrite}, "", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, readKey, err := srv.mcp.CreateMCPKeyForUser(admin.UserID, member.UserID, "edit-read-fixture", []string{mcp.ScopeChatRead}, "", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	const id = "edit-fixture-message"
	if _, _, err := srv.store.InsertMessageForUser(store.Message{MessageID: id, ChannelID: "general", SenderUserID: member.UserID, SenderDeviceID: "fixture-device", KeyEpoch: 1, Ciphertext: "fixture", Nonce: "fixture", CreatedAt: 1}, "member"); err != nil {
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
		status, _ := call(http.MethodPatch, "/api/admin/users/"+member.UserID+"/permissions", adminToken, map[string]any{"permissions": map[string]bool{"can_edit_own_messages": allowed}})
		if status != http.StatusOK {
			t.Fatalf("permission update failed: %d", status)
		}
	}
	check := func(want string) {
		t.Helper()
		msg, err := srv.store.GetMessageByID(id)
		if err != nil || msg.Ciphertext != want || msg.Nonce != want {
			t.Fatalf("persisted edit differs from expected state: err=%v", err)
		}
	}
	editMCP := func(token, value string, wantSuccess bool) {
		t.Helper()
		status, out := call(http.MethodPost, "/mcp", token, map[string]any{
			"jsonrpc": "2.0", "id": 1, "method": "tools/call",
			"params": map[string]any{"name": "chat_edit_message", "arguments": map[string]any{"message_id": id, "ciphertext": value, "nonce": value}},
		})
		result, _ := out["result"].(map[string]any)
		success := status == http.StatusOK && out["error"] == nil && result != nil && result["isError"] != true
		if success != wantSuccess {
			t.Fatalf("MCP edit success=%v want %v", success, wantSuccess)
		}
	}
	editWS := func(value string, wantEvent bool) {
		t.Helper()
		// The correlated pong on the same connection proves the earlier frame was processed.
		sendWSEvent(t, conn, "msg.edit", map[string]any{"message_id": id, "ciphertext": value, "nonce": value})
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := conn.Write(ctx, websocket.MessageText, []byte(`{"t":"ping","id":"edit-barrier"}`)); err != nil {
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
			if ev.Type == "msg.edit" && ev.Payload["message_id"] == id && ev.Payload["ciphertext"] == value {
				seen = true
			}
			if ev.Type == "pong" && ev.ID == "edit-barrier" {
				break
			}
		}
		if seen != wantEvent {
			t.Fatalf("WS edit event=%v want %v", seen, wantEvent)
		}
	}
	editWS("ws-positive", true)
	check("ws-positive")
	grant(false)
	editWS("ws-denied", false)
	check("ws-positive")
	editMCP(key, "mcp-denied", false)
	check("ws-positive")
	grant(true)
	editMCP(readKey, "scope-denied", false)
	check("ws-positive")
	editMCP(key, "mcp-positive", true)
	check("mcp-positive")
	_ = readWSEvent(t, conn, "msg.edit", 5*time.Second)
	grant(false)
	editMCP(key, "mcp-revoked-again", false)
	check("mcp-positive")
	grant(true)
	editWS("ws-regranted", true)
	check("ws-regranted")
}
