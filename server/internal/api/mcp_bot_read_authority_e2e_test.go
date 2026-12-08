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

func TestMCPBotReadAuthorityOverHTTP(t *testing.T) {
	srv, router := newTestServer(t, 3)
	token := createTestSession(t, srv, "bot-read-observer", "admin")
	admin, err := srv.store.GetUserByUsername("bot-read-observer")
	if err != nil {
		t.Fatal(err)
	}
	bot, key, err := srv.mcp.CreateBot(admin.UserID, mcp.CreateBotParams{Username: "readbot"})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(router)
	defer ts.Close()
	conn := dialTestWS(t, ts.URL, token)
	defer conn.CloseNow()
	readWSEvent(t, conn, "voice.snapshot", 3*time.Second)
	const ch = "general"
	type reply struct {
		Seq       int64  `json:"up_to_seq"`
		ChannelID string `json:"channel_id"`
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
	barrier := func(want string, seq int64) {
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
			if ev.Type == "msg.new" || ev.Type == "msg.read" {
				seen++
				if ev.Type != want || ev.Payload["channel_id"] != ch {
					t.Errorf("unexpected event: %s", raw)
				}
				if ev.Type == "msg.read" && (ev.Payload["up_to_seq"] != float64(seq) || ev.Payload["user_id"] != bot.UserID) {
					t.Errorf("read event: %s", raw)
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

	for _, channel := range []string{"read-other", "read-empty"} {
		if err := srv.store.CreateChannel(store.Channel{ChannelID: channel, Name: channel, CreatedBy: admin.UserID, CreatedAt: 1}); err != nil {
			t.Fatal(err)
		}
	}
	seed := func(id, channel string) int64 {
		t.Helper()
		seq, _, err := srv.store.InsertMessageForUser(store.Message{MessageID: id, ChannelID: channel, SenderUserID: admin.UserID, SenderDeviceID: "historical-device", KeyEpoch: 1, Ciphertext: "fixture", Nonce: "nonce", CreatedAt: 1}, "admin")
		if err != nil {
			t.Fatal(err)
		}
		return seq
	}
	first := seed("read-first", ch)
	gap := seed("read-gap", "read-other")
	second := seed("read-second", ch)
	third := seed("read-third", ch)
	foreign := seed("read-foreign", "read-other")
	if _, err := srv.store.UpsertChannelReadForUser(ch, admin.UserID, "admin", third); err != nil {
		t.Fatal(err)
	}
	check := func(want int64) {
		t.Helper()
		reads, err := srv.store.ListChannelReads(ch)
		if err != nil {
			t.Fatal(err)
		}
		got, exists := reads[bot.UserID]
		if got != want || exists != (want > 0) || reads[admin.UserID] != third {
			t.Errorf("cursor state: %v want bot=%d admin=%d", reads, want, third)
		}
	}
	mark := func(seq int64, success bool, want int64) {
		t.Helper()
		result := call("chat_mark_read", map[string]any{"channel_id": ch, "up_to_seq": seq}, success)
		event := ""
		if success {
			event = "msg.read"
			if result.Seq != want || result.ChannelID != ch {
				t.Errorf("cursor reply: %+v", result)
			}
		}
		barrier(event, want)
		check(want)
	}
	mark(foreign, false, 0)
	mark(first, true, first)
	mark(gap, true, gap)
	mark(first, true, gap)
	for _, scopes := range [][]string{{mcp.ScopeChatRead}, {}} {
		if _, err := srv.store.UpdateBot(bot.BotID, store.BotPatch{Scopes: &scopes}, time.Now().Unix()); err != nil {
			t.Fatal(err)
		}
		mark(second, false, gap)
		mark(first, false, gap)
	}
	scopes := []string{mcp.ScopeChatWrite}
	if _, err := srv.store.UpdateBot(bot.BotID, store.BotPatch{Scopes: &scopes}, time.Now().Unix()); err != nil {
		t.Fatal(err)
	}
	mark(second, true, second)
	mark(first, true, second)
	mark(foreign, false, second)
	mark(1<<53, false, second)
	mark(0, false, second)
	call("chat_mark_read", map[string]any{"channel_id": ch, "up_to_seq": 1.5}, false)
	barrier("", 0)
	check(second)
	call("chat_mark_read", map[string]any{"channel_id": "read-empty", "up_to_seq": first}, false)
	barrier("", 0)
	if reads, err := srv.store.ListChannelReads("read-empty"); err != nil || len(reads) != 0 {
		t.Errorf("empty channel cursor: %v %v", reads, err)
	}
	_, replacement, err := srv.mcp.RotateBotKey(bot.BotID, admin.UserID)
	if err != nil {
		t.Fatal(err)
	}
	mark(third, false, second)
	key = replacement
	mark(first, true, second)
	if err := srv.store.RevokeDevice(bot.UserID, "bot-"+bot.BotID); err != nil {
		t.Fatal(err)
	}
	mark(third, false, second)
}
