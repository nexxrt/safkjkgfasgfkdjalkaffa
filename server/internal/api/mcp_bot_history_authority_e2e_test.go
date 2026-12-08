package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"hypercord/server/internal/mcp"
	"hypercord/server/internal/store"
)

func TestMCPBotHistoryAuthorityOverHTTP(t *testing.T) {
	srv, router := newTestServer(t, 3)
	_ = createTestSession(t, srv, "history-observer", "admin")
	admin, err := srv.store.GetUserByUsername("history-observer")
	if err != nil {
		t.Fatal(err)
	}
	bot, key, err := srv.mcp.CreateBot(admin.UserID, mcp.CreateBotParams{Username: "historybot", Scopes: []string{mcp.ScopeChatRead}})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(router)
	defer ts.Close()
	const ch = "general"
	type reply struct {
		ChannelID  string           `json:"channel_id"`
		Messages   []store.Message  `json:"messages"`
		HasMore    bool             `json:"has_more"`
		ReadStates map[string]int64 `json:"read_states"`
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
		if !wantSuccess && out.Result != nil {
			for _, c := range out.Result.Content {
				if strings.Contains(c.Text, "history-ciphertext") {
					t.Error("denied response disclosed ciphertext")
				}
			}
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
	if err := srv.store.CreateChannel(store.Channel{ChannelID: "history-other", Name: "history-other", CreatedBy: admin.UserID, CreatedAt: 1}); err != nil {
		t.Fatal(err)
	}
	seed := func(id, channel string) int64 {
		t.Helper()
		seq, _, err := srv.store.InsertMessageForUser(store.Message{MessageID: id, ChannelID: channel, SenderUserID: admin.UserID, SenderDeviceID: "historical-device", KeyEpoch: 1, Ciphertext: "history-ciphertext", Nonce: "nonce", CreatedAt: 1}, "admin")
		if err != nil {
			t.Fatal(err)
		}
		return seq
	}
	first := seed("history-first", ch)
	seed("history-foreign", "history-other")
	second := seed("history-second", ch)
	if err := srv.store.DeleteMessageForUser("history-first", admin.UserID, "admin"); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.store.UpsertChannelReadForUser(ch, admin.UserID, "admin", second); err != nil {
		t.Fatal(err)
	}
	if got, err := srv.store.ToggleReactionForUser("history-second", admin.UserID, "admin", "fixture"); err != nil || !got {
		t.Fatalf("reaction: %t %v", got, err)
	}
	page := func(forward, success bool) {
		t.Helper()
		args := map[string]any{"channel": "#general", "limit": 1}
		if forward {
			args["after_seq"] = first
		}
		result := call("chat_list_messages", args, success)
		if !success {
			return
		}
		if result.ChannelID != ch || len(result.Messages) != 1 || result.HasMore || result.ReadStates[admin.UserID] != second {
			t.Errorf("page: %+v", result)
			return
		}
		m := result.Messages[0]
		if m.Seq != second || m.MessageID != "history-second" || m.Ciphertext != "history-ciphertext" || len(m.Reactions) != 1 || m.Reactions[0].UserID != admin.UserID {
			t.Errorf("message: %+v", m)
		}
	}
	for _, forward := range []bool{false, true} {
		page(forward, true)
	}
	call("chat_mark_read", map[string]any{"channel_id": ch, "up_to_seq": second}, false)
	for _, scopes := range [][]string{{mcp.ScopeChatWrite}, {}} {
		if _, err := srv.store.UpdateBot(bot.BotID, store.BotPatch{Scopes: &scopes}, time.Now().Unix()); err != nil {
			t.Fatal(err)
		}
		for _, forward := range []bool{false, true} {
			page(forward, false)
		}
	}
	scopes := []string{mcp.ScopeChatRead}
	if _, err := srv.store.UpdateBot(bot.BotID, store.BotPatch{Scopes: &scopes}, time.Now().Unix()); err != nil {
		t.Fatal(err)
	}
	for _, forward := range []bool{false, true} {
		page(forward, true)
	}
	channels := []string{"history-other"}
	if _, err := srv.store.UpdateBot(bot.BotID, store.BotPatch{AllowedChannels: &channels}, time.Now().Unix()); err != nil {
		t.Fatal(err)
	}
	for _, forward := range []bool{false, true} {
		page(forward, false)
	}
	channels = []string{}
	if _, err := srv.store.UpdateBot(bot.BotID, store.BotPatch{AllowedChannels: &channels}, time.Now().Unix()); err != nil {
		t.Fatal(err)
	}
	for _, forward := range []bool{false, true} {
		page(forward, true)
	}
	if _, err := srv.store.DB.Exec("ALTER TABLE channel_reads RENAME TO history_reads_unavailable"); err != nil {
		t.Fatal(err)
	}
	for _, forward := range []bool{false, true} {
		page(forward, false)
	}
	if _, err := srv.store.DB.Exec("ALTER TABLE history_reads_unavailable RENAME TO channel_reads"); err != nil {
		t.Fatal(err)
	}
	_, replacement, err := srv.mcp.RotateBotKey(bot.BotID, admin.UserID)
	if err != nil {
		t.Fatal(err)
	}
	page(false, false)
	key = replacement
	page(true, true)
	if err := srv.store.RevokeDevice(bot.UserID, "bot-"+bot.BotID); err != nil {
		t.Fatal(err)
	}
	for _, forward := range []bool{false, true} {
		page(forward, false)
	}
}
