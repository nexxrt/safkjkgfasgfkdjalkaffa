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

func TestMCPBotPinAuthorityOverHTTP(t *testing.T) {
	srv, router := newTestServer(t, 3)
	token := createTestSession(t, srv, "bot-pin-observer", "admin")
	admin, err := srv.store.GetUserByUsername("bot-pin-observer")
	if err != nil {
		t.Fatal(err)
	}
	bot, key, err := srv.mcp.CreateBot(admin.UserID, mcp.CreateBotParams{Username: "pinbot"})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(router)
	defer ts.Close()
	conn := dialTestWS(t, ts.URL, token)
	defer conn.CloseNow()
	readWSEvent(t, conn, "voice.snapshot", 3*time.Second)
	id := "bot-pin-target"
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
	barrier := func(want string, pinned bool) {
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
			if ev.Type == "msg.new" || ev.Type == "msg.pin" {
				seen++
				if ev.Type != want || ev.Payload["message_id"] != id {
					t.Errorf("unexpected event: %s", raw)
				}
				if ev.Type == "msg.pin" && ev.Payload["pinned"] != pinned {
					t.Errorf("pin state: %s", raw)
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
	var initialDigest []byte
	if err := srv.store.DB.QueryRow("SELECT send_attempt_digest FROM messages WHERE message_id=?", id).Scan(&initialDigest); err != nil || len(initialDigest) != 32 {
		t.Fatalf("digest: %d %v", len(initialDigest), err)
	}
	pin := func(pinned, wantSuccess, wantState bool) {
		t.Helper()
		call("chat_pin_message", map[string]any{"message_id": id, "pinned": pinned}, wantSuccess)
		event := ""
		if wantSuccess {
			event = "msg.pin"
		}
		barrier(event, pinned)
		m, err := srv.store.GetMessageByID(id)
		if err != nil || m.Pinned != wantState || m.Deleted || m.Ciphertext != "original" || m.Nonce != "nonce" {
			t.Errorf("persisted pin: %+v %v", m, err)
		}
		var digest []byte
		if err := srv.store.DB.QueryRow("SELECT send_attempt_digest FROM messages WHERE message_id=?", id).Scan(&digest); err != nil || !bytes.Equal(digest, initialDigest) {
			t.Errorf("pin changed digest: %v", err)
		}
	}
	for _, pinned := range []bool{false, true} {
		pin(!pinned, true, !pinned)
		for _, scopes := range [][]string{{mcp.ScopeChatRead}, {}} {
			if _, err := srv.store.UpdateBot(bot.BotID, store.BotPatch{Scopes: &scopes}, time.Now().Unix()); err != nil {
				t.Fatal(err)
			}
			pin(pinned, false, !pinned)
		}
		scopes := []string{mcp.ScopeChatWrite}
		if _, err := srv.store.UpdateBot(bot.BotID, store.BotPatch{Scopes: &scopes}, time.Now().Unix()); err != nil {
			t.Fatal(err)
		}
		pin(pinned, true, pinned)
	}
	_, replacement, err := srv.mcp.RotateBotKey(bot.BotID, admin.UserID)
	if err != nil {
		t.Fatal(err)
	}
	pin(false, false, true)
	key = replacement
	pin(false, true, false)
	pin(true, true, true)
	if err := srv.store.RevokeDevice(bot.UserID, "bot-"+bot.BotID); err != nil {
		t.Fatal(err)
	}
	pin(false, false, true)
}
