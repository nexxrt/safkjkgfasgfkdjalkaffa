package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/coder/websocket"
	"hypercord/server/internal/mcp"
	"hypercord/server/internal/store"
)

func TestMessageDeleteAuthorityTransportParity(t *testing.T) {
	srv, h := newTestServer(t, 10)
	adminToken := createTestSession(t, srv, "delete-admin", "admin")
	memberToken := createTestSession(t, srv, "delete-member", "member")
	admin, err := srv.store.GetUserByUsername("delete-admin")
	if err != nil {
		t.Fatal(err)
	}
	member, err := srv.store.GetUserByUsername("delete-member")
	if err != nil {
		t.Fatal(err)
	}
	_, key, err := srv.mcp.CreateMCPKeyForUser(admin.UserID, member.UserID, "delete-fixture", []string{mcp.ScopeChatWrite}, "", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, readKey, err := srv.mcp.CreateMCPKeyForUser(admin.UserID, member.UserID, "delete-read-fixture", []string{mcp.ScopeChatRead}, "", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	seed := func(id string, foreign bool) {
		t.Helper()
		sender := member.UserID
		if foreign {
			sender = admin.UserID
		}
		if _, _, err := srv.store.InsertMessageForUser(store.Message{MessageID: id, ChannelID: "general", SenderUserID: sender, SenderDeviceID: "fixture-device", KeyEpoch: 1, Ciphertext: "fixture", Nonce: "fixture", CreatedAt: 1}, "member"); err != nil {
			t.Fatal(err)
		}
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
	grant := func(own, other bool) {
		t.Helper()
		status, _ := call(http.MethodPatch, "/api/admin/users/"+member.UserID+"/permissions", adminToken, map[string]any{"permissions": map[string]bool{"can_delete_own_messages": own, "can_delete_any_messages": other}})
		if status != http.StatusOK {
			t.Fatalf("permission update failed: %d", status)
		}
	}
	check := func(id string, want bool) {
		t.Helper()
		msg, err := srv.store.GetMessageByID(id)
		if err != nil || msg.Deleted != want {
			t.Fatalf("persisted deletion differs from expected: err=%v", err)
		}
		if want && (msg.Ciphertext != "" || msg.Nonce != "") {
			t.Fatal("deleted payload survived")
		}
		if !want && (msg.Ciphertext != "fixture" || msg.Nonce != "fixture") {
			t.Fatal("denied deletion changed payload")
		}
	}
	deleteMCP := func(token, id string, wantSuccess bool) {
		t.Helper()
		status, out := call(http.MethodPost, "/mcp", token, map[string]any{
			"jsonrpc": "2.0", "id": 1, "method": "tools/call",
			"params": map[string]any{"name": "chat_delete_message", "arguments": map[string]any{"message_id": id}},
		})
		result, _ := out["result"].(map[string]any)
		success := status == http.StatusOK && out["error"] == nil && result != nil && result["isError"] != true
		if success != wantSuccess {
			t.Fatalf("MCP delete success=%v want %v", success, wantSuccess)
		}
		check(id, wantSuccess)
		if wantSuccess {
			_ = readWSEvent(t, conn, "msg.delete", 5*time.Second)
		}
	}
	deleteWS := func(id string, wantEvent bool) {
		t.Helper()
		sendWSEvent(t, conn, "msg.delete", map[string]any{"message_id": id})
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := conn.Write(ctx, websocket.MessageText, []byte(`{"t":"ping","id":"delete-barrier"}`)); err != nil {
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
			if ev.Type == "msg.delete" && ev.Payload["message_id"] == id {
				seen = true
			}
			if ev.Type == "pong" && ev.ID == "delete-barrier" {
				break
			}
		}
		if seen != wantEvent {
			t.Fatalf("WS delete event=%v want %v", seen, wantEvent)
		}
		check(id, wantEvent)
	}
	for i, tc := range []struct {
		name                      string
		own, other, foreign, want bool
	}{
		{"owner revoked", false, false, false, false},
		{"moderator grant", false, true, true, true},
		{"other-only cannot delete own", false, true, false, false},
		{"owner grant", true, false, false, true},
		{"moderator revoked", true, false, true, false},
		{"both granted own", true, true, false, true},
		{"both granted foreign", true, true, true, true},
	} {
		t.Log(tc.name)
		{
			grant(tc.own, tc.other)
			wsID := fmt.Sprintf("delete-ws-%d", i)
			mcpID := fmt.Sprintf("delete-mcp-%d", i)
			seed(wsID, tc.foreign)
			seed(mcpID, tc.foreign)
			deleteMCP(key, mcpID, tc.want)
			deleteWS(wsID, tc.want)
		}
	}
	grant(true, true)
	seed("delete-scope-denied", false)
	deleteMCP(readKey, "delete-scope-denied", false)
}
