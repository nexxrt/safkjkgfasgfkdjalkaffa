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

func TestMCPBotDeleteAuthorityOverHTTP(t *testing.T) {
	srv, router := newTestServer(t, 3)
	token := createTestSession(t, srv, "bot-delete-observer", "admin")
	admin, err := srv.store.GetUserByUsername("bot-delete-observer")
	if err != nil {
		t.Fatal(err)
	}
	bot, key, err := srv.mcp.CreateBot(admin.UserID, mcp.CreateBotParams{Username: "deletebot"})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(router)
	defer ts.Close()
	conn := dialTestWS(t, ts.URL, token)
	defer conn.CloseNow()
	readWSEvent(t, conn, "voice.snapshot", 3*time.Second)
	id := "bot-delete-control"
	type reply struct {
		Seq      int64 `json:"seq"`
		Inserted bool  `json:"inserted"`
	}
	call := func(tool string, args map[string]any, wantSuccess bool) reply {
		t.Helper()
		raw, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": tool, "arguments": args}})
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequest(http.MethodPost, ts.URL+"/mcp", bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set("Content-Type", "application/json")
		client := &http.Client{Timeout: 5 * time.Second}
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var out struct {
			Error  any `json:"error"`
			Result *struct {
				IsError bool `json:"isError"`
				Content []struct {
					Text string `json:"text"`
				} `json:"content"`
			} `json:"result"`
		}
		if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
		success := res.StatusCode == http.StatusOK && out.Error == nil && out.Result != nil && !out.Result.IsError
		if success != wantSuccess {
			t.Errorf("%s success=%t want=%t", tool, success, wantSuccess)
		}
		var result reply
		if success {
			if len(out.Result.Content) != 1 {
				t.Fatal("MCP content count")
			}
			if err := json.Unmarshal([]byte(out.Result.Content[0].Text), &result); err != nil {
				t.Fatal(err)
			}
		}
		return result
	}
	barrier := func(want string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := conn.Write(ctx, websocket.MessageText, []byte(`{"t":"ping","id":"attempt-barrier"}`)); err != nil {
			t.Fatal(err)
		}
		seen := 0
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
			if ev.Type == "msg.new" || ev.Type == "msg.delete" {
				seen++
				if ev.Type != want || ev.Payload["message_id"] != id {
					t.Errorf("unexpected event: %s", raw)
				}
				if ev.Type == "msg.new" && (ev.Payload["sender_user_id"] != bot.UserID || ev.Payload["sender_device_id"] != "bot-"+bot.BotID) {
					t.Errorf("bot attribution: %s", raw)
				}
			}
			if ev.Type == "pong" && ev.ID == "attempt-barrier" {
				break
			}
		}
		expected := 0
		if want != "" {
			expected = 1
		}
		if seen != expected {
			t.Errorf("events: %d want %d", seen, expected)
		}
	}

	seed := func(name string) {
		t.Helper()
		id = name
		args := map[string]any{"message_id": id, "channel_id": "general", "ciphertext": "original", "nonce": "nonce"}
		if result := call("chat_send_message", args, true); !result.Inserted {
			t.Fatal("initial send")
		}
		barrier("msg.new")
	}
	remove := func(want bool) {
		t.Helper()
		call("chat_delete_message", map[string]any{"message_id": id}, want)
		event := ""
		if want {
			event = "msg.delete"
		}
		barrier(event)
		m, err := srv.store.GetMessageByID(id)
		if err != nil || m.Deleted != want {
			t.Errorf("persisted deletion: %+v %v", m, err)
		}
		var digest []byte
		if err := srv.store.DB.QueryRow("SELECT send_attempt_digest FROM messages WHERE message_id=?", id).Scan(&digest); err != nil {
			t.Fatal(err)
		}
		if want && (m.Ciphertext != "" || m.Nonce != "" || digest != nil) {
			t.Error("deleted payload/digest retained")
		}
		if !want && (m.Ciphertext != "original" || m.Nonce != "nonce" || len(digest) != 32) {
			t.Error("denied deletion changed payload/digest")
		}
	}
	seed("positive")
	remove(true)
	seed("scope-target")
	for _, scopes := range [][]string{{mcp.ScopeChatRead}, {}} {
		if _, err := srv.store.UpdateBot(bot.BotID, store.BotPatch{Scopes: &scopes}, time.Now().Unix()); err != nil {
			t.Fatal(err)
		}
		remove(false)
	}
	scopes := []string{mcp.ScopeChatWrite}
	if _, err := srv.store.UpdateBot(bot.BotID, store.BotPatch{Scopes: &scopes}, time.Now().Unix()); err != nil {
		t.Fatal(err)
	}
	remove(true)
	seed("rotation-target")
	_, replacement, err := srv.mcp.RotateBotKey(bot.BotID, admin.UserID)
	if err != nil {
		t.Fatal(err)
	}
	remove(false)
	key = replacement
	remove(true)
	seed("device-target")
	if err := srv.store.RevokeDevice(bot.UserID, "bot-"+bot.BotID); err != nil {
		t.Fatal(err)
	}
	remove(false)
}
