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

func TestMCPBotTodoAuthorityOverHTTP(t *testing.T) {
	srv, router := newTestServer(t, 3)
	token := createTestSession(t, srv, "bot-todo-observer", "admin")
	admin, err := srv.store.GetUserByUsername("bot-todo-observer")
	if err != nil {
		t.Fatal(err)
	}
	bot, key, err := srv.mcp.CreateBot(admin.UserID, mcp.CreateBotParams{Username: "todobot"})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(router)
	defer ts.Close()
	conn := dialTestWS(t, ts.URL, token)
	defer conn.CloseNow()
	readWSEvent(t, conn, "voice.snapshot", 3*time.Second)
	id := "bot-todo-target"
	type reply struct {
		Done      *bool  `json:"done"`
		ItemIdx   *int   `json:"item_idx"`
		MessageID string `json:"message_id"`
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
	barrier := func(want string, idx int, done bool) {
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
			if ev.Type == "msg.new" || ev.Type == "msg.todo.toggle" {
				seen++
				if ev.Type != want || ev.Payload["message_id"] != id {
					t.Errorf("unexpected event: %s", raw)
				}
				if ev.Type == "msg.todo.toggle" && (ev.Payload["done"] != done || ev.Payload["user_id"] != bot.UserID || ev.Payload["item_idx"] != float64(idx)) {
					t.Errorf("todo event: %s", raw)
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
	if err := srv.store.SetTodoCheckForUser(id, 1000, true, admin.UserID, "admin"); err != nil {
		t.Fatal(err)
	}
	if err := srv.store.SetTodoCheckForUser(id, 0, false, admin.UserID, "admin"); err != nil {
		t.Fatal(err)
	}
	var initialDigest []byte
	if err := srv.store.DB.QueryRow("SELECT send_attempt_digest FROM messages WHERE message_id=?", id).Scan(&initialDigest); err != nil || len(initialDigest) != 32 {
		t.Fatalf("digest: %d %v", len(initialDigest), err)
	}
	check := func(idx int, want bool) {
		t.Helper()
		var got int
		if err := srv.store.DB.QueryRow("SELECT done FROM todo_checks WHERE message_id=? AND item_idx=?", id, idx).Scan(&got); err != nil || got < 0 || got > 1 || (got == 1) != want {
			t.Errorf("persisted todo: %d %d want %t %v", idx, got, want, err)
		}
	}
	set := func(idx int, done, wantSuccess, wantState bool) {
		t.Helper()
		result := call("chat_toggle_todo", map[string]any{"message_id": id, "item_idx": idx, "done": done}, wantSuccess)
		event := ""
		if wantSuccess {
			event = "msg.todo.toggle"
			if result.Done == nil || *result.Done != done || result.ItemIdx == nil || *result.ItemIdx != idx || result.MessageID != id {
				t.Errorf("todo reply: %+v", result)
			}
		}
		barrier(event, idx, done)
		check(idx, wantState)
		if idx != 1000 {
			check(1000, true)
		}
		m, err := srv.store.GetMessageByID(id)
		if err != nil || m.Deleted || m.Ciphertext != "original" || m.Nonce != "nonce" {
			t.Errorf("message changed: %+v %v", m, err)
		}
		var digest []byte
		if err := srv.store.DB.QueryRow("SELECT send_attempt_digest FROM messages WHERE message_id=?", id).Scan(&digest); err != nil || !bytes.Equal(digest, initialDigest) {
			t.Errorf("todo changed digest: %v", err)
		}
	}
	set(1000, false, true, false)
	set(1000, true, true, true)
	set(0, true, true, true)
	for _, done := range []bool{false, true} {
		for _, scopes := range [][]string{{mcp.ScopeChatRead}, {}} {
			if _, err := srv.store.UpdateBot(bot.BotID, store.BotPatch{Scopes: &scopes}, time.Now().Unix()); err != nil {
				t.Fatal(err)
			}
			set(0, done, false, !done)
			call("chat_toggle_todo", map[string]any{"message_id": id, "item_idx": 1, "done": done}, false)
			barrier("", 1, done)
			var n int
			if err := srv.store.DB.QueryRow("SELECT COUNT(*) FROM todo_checks WHERE message_id=? AND item_idx=1", id).Scan(&n); err != nil || n != 0 {
				t.Errorf("denied new todo: %d %v", n, err)
			}
		}
		scopes := []string{mcp.ScopeChatWrite}
		if _, err := srv.store.UpdateBot(bot.BotID, store.BotPatch{Scopes: &scopes}, time.Now().Unix()); err != nil {
			t.Fatal(err)
		}
		set(0, done, true, done)
	}
	for _, args := range []map[string]any{
		{"message_id": id, "item_idx": -1, "done": true},
		{"message_id": id, "item_idx": 1001, "done": true},
		{"message_id": id, "item_idx": 0.5, "done": true},
		{"message_id": id, "item_idx": 0, "done": "true"},
		{"message_id": id, "item_idx": 0},
		{"message_id": id, "done": true},
	} {
		call("chat_toggle_todo", args, false)
		barrier("", 0, true)
		check(0, true)
		check(1000, true)
		var n int
		if err := srv.store.DB.QueryRow("SELECT COUNT(*) FROM todo_checks WHERE message_id=? AND item_idx NOT IN (0,1000)", id).Scan(&n); err != nil || n != 0 {
			t.Errorf("unexpected todo: %d %v", n, err)
		}
	}
	_, replacement, err := srv.mcp.RotateBotKey(bot.BotID, admin.UserID)
	if err != nil {
		t.Fatal(err)
	}
	set(0, false, false, true)
	key = replacement
	set(0, false, true, false)
	set(0, true, true, true)
	if err := srv.store.RevokeDevice(bot.UserID, "bot-"+bot.BotID); err != nil {
		t.Fatal(err)
	}
	set(0, false, false, true)
}
