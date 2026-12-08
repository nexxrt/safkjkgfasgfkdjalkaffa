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

func TestMCPBotSingleMessageAuthorityOverHTTP(t *testing.T) {
	srv, router := newTestServer(t, 3)
	_ = createTestSession(t, srv, "single-observer", "admin")
	_ = createTestSession(t, srv, "single-peer", "member")
	admin, err := srv.store.GetUserByUsername("single-observer")
	if err != nil {
		t.Fatal(err)
	}
	peer, err := srv.store.GetUserByUsername("single-peer")
	if err != nil {
		t.Fatal(err)
	}
	bot, key, err := srv.mcp.CreateBot(admin.UserID, mcp.CreateBotParams{Username: "singlebot", Scopes: []string{mcp.ScopeChatRead}})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(router)
	defer ts.Close()
	type reply struct {
		Message store.Message `json:"message"`
		Denial  string        `json:"-"`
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
				if strings.Contains(c.Text, "single-ciphertext") {
					t.Error("denied response disclosed ciphertext")
				}
			}
		}
		var result reply
		if !success && out.Result != nil && len(out.Result.Content) == 1 {
			result.Denial = out.Result.Content[0].Text
		}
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
	seed := func(id, ch, uid, role string) int64 {
		t.Helper()
		seq, _, err := srv.store.InsertMessageForUser(store.Message{MessageID: id, ChannelID: ch, SenderUserID: uid, SenderDeviceID: "historical-device", KeyEpoch: 1, Ciphertext: "single-ciphertext", Nonce: "nonce", CreatedAt: 1}, role)
		if err != nil {
			t.Fatal(err)
		}
		return seq
	}
	seq := seed("single-live", "general", admin.UserID, "admin")
	seed("single-deleted", "general", admin.UserID, "admin")
	if err := srv.store.DeleteMessageForUser("single-deleted", admin.UserID, "admin"); err != nil {
		t.Fatal(err)
	}
	if err := srv.store.CreateChannelWithACL(store.Channel{ChannelID: "single-other", Name: "single-other", CreatedBy: admin.UserID, CreatedAt: 1, AllowedUsers: []string{admin.UserID, bot.UserID}}); err != nil {
		t.Fatal(err)
	}
	seed("single-private", "single-other", admin.UserID, "admin")
	dm, err := srv.store.GetOrCreateDMChannel(bot.UserID, peer.UserID)
	if err != nil {
		t.Fatal(err)
	}
	seed("single-dm", dm.ChannelID, peer.UserID, "member")
	get := func(id string, success bool) reply {
		t.Helper()
		return call("chat_get_message", map[string]any{"message_id": id}, success)
	}
	live := func() {
		t.Helper()
		m := get("single-live", true).Message
		if m.Seq != seq || m.MessageID != "single-live" || m.ChannelID != "general" || m.Ciphertext != "single-ciphertext" || m.Nonce != "nonce" || m.SenderUserID != admin.UserID || m.Deleted {
			t.Errorf("live envelope: %+v", m)
		}
		m = get("single-deleted", true).Message
		if m.MessageID != "single-deleted" || !m.Deleted || m.Ciphertext != "" || m.Nonce != "" {
			t.Errorf("deleted envelope: %+v", m)
		}
	}
	live()
	if m := get("single-private", true).Message; m.ChannelID != "single-other" {
		t.Errorf("private envelope: %+v", m)
	}
	if m := get("single-dm", true).Message; m.ChannelID != dm.ChannelID {
		t.Errorf("DM envelope: %+v", m)
	}
	if err := srv.store.UpdateChannel("single-other", "single-other", []string{admin.UserID}); err != nil {
		t.Fatal(err)
	}
	missing := get("single-missing", false)
	denied := get("single-private", false)
	if missing.Denial == "" || missing.Denial != denied.Denial {
		t.Errorf("different denial for absent/protected ID: %q / %q", missing.Denial, denied.Denial)
	}
	for _, id := range []string{"", "bad id"} {
		get(id, false)
	}
	botKey := key
	_, adminKey, err := srv.mcp.CreateMCPKeyForUser(admin.UserID, admin.UserID, "single-personal", []string{mcp.ScopeChatRead}, "", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	key = adminKey
	live()
	if got := get("single-dm", false); got.Denial != missing.Denial {
		t.Errorf("third-party admin DM denial: %q", got.Denial)
	}
	key = botKey
	call("chat_mark_read", map[string]any{"channel_id": "general", "up_to_seq": seq}, false)
	for _, scopes := range [][]string{{mcp.ScopeChatWrite}, {}} {
		if _, err := srv.store.UpdateBot(bot.BotID, store.BotPatch{Scopes: &scopes}, time.Now().Unix()); err != nil {
			t.Fatal(err)
		}
		get("single-live", false)
		get("single-deleted", false)
	}
	scopes := []string{mcp.ScopeChatRead}
	if _, err := srv.store.UpdateBot(bot.BotID, store.BotPatch{Scopes: &scopes}, time.Now().Unix()); err != nil {
		t.Fatal(err)
	}
	live()
	channels := []string{"single-other"}
	if _, err := srv.store.UpdateBot(bot.BotID, store.BotPatch{AllowedChannels: &channels}, time.Now().Unix()); err != nil {
		t.Fatal(err)
	}
	get("single-live", false)
	get("single-deleted", false)
	channels = []string{}
	if _, err := srv.store.UpdateBot(bot.BotID, store.BotPatch{AllowedChannels: &channels}, time.Now().Unix()); err != nil {
		t.Fatal(err)
	}
	live()
	_, replacement, err := srv.mcp.RotateBotKey(bot.BotID, admin.UserID)
	if err != nil {
		t.Fatal(err)
	}
	get("single-live", false)
	key = replacement
	live()
	if err := srv.store.RevokeDevice(bot.UserID, "bot-"+bot.BotID); err != nil {
		t.Fatal(err)
	}
	get("single-live", false)
	get("single-deleted", false)
}
