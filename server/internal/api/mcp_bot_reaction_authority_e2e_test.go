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

func TestMCPBotReactionAuthorityOverHTTP(t *testing.T) {
	srv, router := newTestServer(t, 3)
	token := createTestSession(t, srv, "bot-reaction-observer", "admin")
	admin, err := srv.store.GetUserByUsername("bot-reaction-observer")
	if err != nil {
		t.Fatal(err)
	}
	bot, key, err := srv.mcp.CreateBot(admin.UserID, mcp.CreateBotParams{Username: "reactionbot"})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(router)
	defer ts.Close()
	conn := dialTestWS(t, ts.URL, token)
	defer conn.CloseNow()
	readWSEvent(t, conn, "voice.snapshot", 3*time.Second)
	id := "bot-reaction-target"
	const emoji = "👍"
	type reply struct {
		Active *bool `json:"active"`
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
	barrier := func(want string, active bool) {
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
			if ev.Type == "msg.new" || ev.Type == "msg.react" {
				seen++
				if ev.Type != want || ev.Payload["message_id"] != id {
					t.Errorf("unexpected event: %s", raw)
				}
				if ev.Type == "msg.react" && (ev.Payload["active"] != active || ev.Payload["user_id"] != bot.UserID || ev.Payload["emoji"] != emoji) {
					t.Errorf("reaction event: %s", raw)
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

	if _, _, err := srv.store.InsertMessageForUser(store.Message{MessageID: id, ChannelID: "general", SenderUserID: admin.UserID, SenderDeviceID: "historical-device", KeyEpoch: 1, Ciphertext: "original", Nonce: "nonce", CreatedAt: 1}, "admin"); err != nil {
		t.Fatal(err)
	}
	if got, err := srv.store.ToggleReactionForUser(id, admin.UserID, "admin", emoji); err != nil || !got {
		t.Fatalf("peer seed: %t %v", got, err)
	}
	var initialDigest []byte
	if err := srv.store.DB.QueryRow("SELECT send_attempt_digest FROM messages WHERE message_id=?", id).Scan(&initialDigest); err != nil || len(initialDigest) != 32 {
		t.Fatalf("digest: %d %v", len(initialDigest), err)
	}
	toggle := func(wantSuccess, wantState bool) {
		t.Helper()
		result := call("chat_toggle_reaction", map[string]any{"message_id": id, "emoji": emoji}, wantSuccess)
		event := ""
		if wantSuccess {
			event = "msg.react"
			if result.Active == nil || *result.Active != wantState {
				t.Errorf("reaction reply: %+v", result)
			}
		}
		barrier(event, wantState)
		for _, u := range []struct {
			id     string
			active bool
		}{{bot.UserID, wantState}, {admin.UserID, true}} {
			var count int
			if err := srv.store.DB.QueryRow("SELECT COUNT(*) FROM reactions WHERE message_id=? AND user_id=? AND emoji=?", id, u.id, emoji).Scan(&count); err != nil || count > 1 || (count == 1) != u.active {
				t.Errorf("persisted reaction: %s %d want %t %v", u.id, count, u.active, err)
			}
		}
		m, err := srv.store.GetMessageByID(id)
		if err != nil || m.Deleted || m.Ciphertext != "original" || m.Nonce != "nonce" {
			t.Errorf("message changed: %+v %v", m, err)
		}
		var digest []byte
		if err := srv.store.DB.QueryRow("SELECT send_attempt_digest FROM messages WHERE message_id=?", id).Scan(&digest); err != nil || !bytes.Equal(digest, initialDigest) {
			t.Errorf("reaction changed digest: %v", err)
		}
	}
	for _, active := range []bool{false, true} {
		// Seed the opposite state only when necessary; keep exact toggle counts.
		if !active {
			toggle(true, true)
		}
		for _, scopes := range [][]string{{mcp.ScopeChatRead}, {}} {
			if _, err := srv.store.UpdateBot(bot.BotID, store.BotPatch{Scopes: &scopes}, time.Now().Unix()); err != nil {
				t.Fatal(err)
			}
			toggle(false, !active)
		}
		scopes := []string{mcp.ScopeChatWrite}
		if _, err := srv.store.UpdateBot(bot.BotID, store.BotPatch{Scopes: &scopes}, time.Now().Unix()); err != nil {
			t.Fatal(err)
		}
		toggle(true, active)
	}
	_, replacement, err := srv.mcp.RotateBotKey(bot.BotID, admin.UserID)
	if err != nil {
		t.Fatal(err)
	}
	toggle(false, true)
	key = replacement
	toggle(true, false)
	toggle(true, true)
	if err := srv.store.RevokeDevice(bot.UserID, "bot-"+bot.BotID); err != nil {
		t.Fatal(err)
	}
	toggle(false, true)
}
