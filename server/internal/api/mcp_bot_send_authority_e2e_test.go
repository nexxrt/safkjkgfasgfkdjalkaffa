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

func TestMCPBotSendAuthorityOverHTTP(t *testing.T) {
	srv, router := newTestServer(t, 3)
	token := createTestSession(t, srv, "bot-observer", "admin")
	admin, err := srv.store.GetUserByUsername("bot-observer")
	if err != nil {
		t.Fatal(err)
	}
	bot, botKey, err := srv.mcp.CreateBot(admin.UserID, mcp.CreateBotParams{Username: "authoritybot"})
	if err != nil {
		t.Fatal(err)
	}
	_, adminKey, err := srv.mcp.CreateMCPKeyForUser(admin.UserID, admin.UserID, "bot-delegate-fixture", []string{mcp.ScopeChatWrite}, "", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(router)
	defer ts.Close()
	conn := dialTestWS(t, ts.URL, token)
	defer conn.CloseNow()
	readWSEvent(t, conn, "voice.snapshot", 3*time.Second)
	id := "bot-control"
	key := botKey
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
			if ev.Type == "msg.new" || ev.Type == "msg.edit" {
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

	args := map[string]any{"bot_id": bot.BotID, "message_id": id, "channel_id": "general", "ciphertext": "fixture", "nonce": "nonce"}
	first := call("chat_send_message", args, true)
	if !first.Inserted || first.Seq <= 0 {
		t.Fatal("initial send")
	}
	barrier("msg.new")
	for _, credential := range []string{botKey, adminKey} {
		key = credential
		exact := call("bots_send_message", args, true)
		if exact.Inserted || exact.Seq != first.Seq {
			t.Errorf("exact retry: %+v", exact)
		}
		barrier("")
	}
	// Empty and read-only bot grants must not permit delegation, even by admin.
	for _, scopes := range [][]string{{mcp.ScopeChatRead}, {}} {
		if _, err := srv.store.UpdateBot(bot.BotID, store.BotPatch{Scopes: &scopes}, time.Now().Unix()); err != nil {
			t.Fatal(err)
		}
		for _, pair := range []struct{ key, tool string }{{botKey, "chat_send_message"}, {botKey, "bots_send_message"}, {adminKey, "bots_send_message"}} {
			key = pair.key
			args["message_id"] = id
			call(pair.tool, args, false)
			barrier("")
			args["message_id"] = "denied-bot-send"
			call(pair.tool, args, false)
			barrier("")
		}
	}
	scopes := []string{mcp.ScopeChatWrite}
	if _, err := srv.store.UpdateBot(bot.BotID, store.BotPatch{Scopes: &scopes}, time.Now().Unix()); err != nil {
		t.Fatal(err)
	}
	_, replacement, err := srv.mcp.RotateBotKey(bot.BotID, admin.UserID)
	if err != nil {
		t.Fatal(err)
	}
	key = botKey
	args["message_id"] = id
	call("chat_send_message", args, false)
	barrier("")
	key = replacement
	exact := call("chat_send_message", args, true)
	if exact.Inserted || exact.Seq != first.Seq {
		t.Errorf("rotated key retry: %+v", exact)
	}
	barrier("")
	id = "bot-replacement-send"
	args["message_id"] = id
	if v := call("bots_send_message", args, true); !v.Inserted || v.Seq <= first.Seq {
		t.Errorf("replacement send: %+v", v)
	}
	barrier("msg.new")
	var n int
	if err := srv.store.DB.QueryRow("SELECT COUNT(*) FROM messages WHERE message_id='denied-bot-send'").Scan(&n); err != nil || n != 0 {
		t.Fatalf("denied persisted: %d %v", n, err)
	}
}
