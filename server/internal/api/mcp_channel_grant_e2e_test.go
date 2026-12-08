package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"hypercord/server/internal/mcp"
	"hypercord/server/internal/store"
)

func TestMCPChannelGrantOverHTTPAndWebSocket(t *testing.T) {
	for _, route := range []string{"rest", "rpc"} {
		for _, tc := range []struct {
			name, mode string
			key, bot   []string
			want       []string
		}{
			{"unrestricted", "unrestricted", nil, nil, []string{"general", "other", "__none__", "voice-general"}},
			{"overlap", "restricted", []string{" general ", "other"}, []string{"general"}, []string{"general"}},
			{"disjoint", "none", []string{"general"}, []string{"other"}, nil},
			{"invalid_key", "none", []string{" "}, nil, nil},
			{"invalid_bot", "none", nil, []string{" "}, nil},
			{"literal", "restricted", []string{"__none__"}, []string{"__none__"}, []string{"__none__"}},
		} {
			t.Run(route+"/"+tc.name, func(t *testing.T) {
				srv, router := newTestServer(t, 3)
				_ = createTestSession(t, srv, "grant-observer", "admin")
				admin, err := srv.store.GetUserByUsername("grant-observer")
				if err != nil {
					t.Fatal(err)
				}
				for _, ch := range []string{"other", "__none__"} {
					if err := srv.store.CreateChannelWithACL(store.Channel{ChannelID: ch, Name: ch, CreatedBy: admin.UserID, CreatedAt: 1}); err != nil {
						t.Fatal(err)
					}
				}
				bot, key, err := srv.mcp.CreateBot(admin.UserID, mcp.CreateBotParams{Username: "grantbot", Scopes: []string{mcp.ScopeChatRead, mcp.ScopeChatWrite, mcp.ScopeChannelsRead}})
				if err != nil {
					t.Fatal(err)
				}
				actor, err := srv.mcp.AuthenticateKey(key)
				if err != nil {
					t.Fatal(err)
				}
				encode := func(v []string) string {
					t.Helper()
					if v == nil {
						v = []string{}
					}
					b, err := json.Marshal(v)
					if err != nil {
						t.Fatal(err)
					}
					return string(b)
				}
				if _, err := srv.store.DB.Exec("UPDATE mcp_api_keys SET allowed_channels_json=? WHERE key_id=?", encode(tc.key), actor.KeyID); err != nil {
					t.Fatal(err)
				}
				if _, err := srv.store.DB.Exec("UPDATE bots SET allowed_channels_json=? WHERE bot_id=?", encode(tc.bot), bot.BotID); err != nil {
					t.Fatal(err)
				}
				ts := httptest.NewServer(router)
				defer ts.Close()
				client := &http.Client{Timeout: 5 * time.Second}
				call := func(tool string, args map[string]any, success bool) map[string]any {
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
					ok := res.StatusCode == http.StatusOK && out.Error == nil && out.Result != nil && !out.Result.IsError
					if ok != success {
						t.Errorf("%s success=%t want=%t", tool, ok, success)
					}
					if !ok {
						return nil
					}
					if len(out.Result.Content) != 1 {
						t.Fatal("MCP content count")
					}
					var result map[string]any
					if err := json.Unmarshal([]byte(out.Result.Content[0].Text), &result); err != nil {
						t.Fatal(err)
					}
					return result
				}
				wanted := map[string]bool{}
				for _, ch := range tc.want {
					wanted[ch] = true
				}
				listing := call("channels_list", nil, true)
				channels, ok := listing["channels"].([]any)
				if !ok {
					t.Fatalf("channel listing: %v", listing)
				}
				if len(channels) != len(wanted) {
					t.Errorf("HTTP channel count: %d want %d", len(channels), len(wanted))
				}
				for _, ch := range channels {
					id := ch.(map[string]any)["channel_id"].(string)
					if !wanted[id] {
						t.Errorf("HTTP unexpected channel: %s", id)
					}
				}
				who := call("mcp_whoami", nil, true)
				if who["channel_access"] != tc.mode {
					t.Errorf("diagnostic channel access: %v want %s", who["channel_access"], tc.mode)
				}
				allowed, ok := who["allowed_channels"].([]any)
				if !ok {
					t.Fatalf("diagnostic channels: %v", who)
				}
				expectedCount := len(wanted)
				if tc.mode == "unrestricted" {
					expectedCount = 0
				}
				if len(allowed) != expectedCount {
					t.Errorf("diagnostic grant count: %d want %d", len(allowed), expectedCount)
				}
				for _, v := range allowed {
					if !wanted[v.(string)] {
						t.Errorf("diagnostic unexpected grant: %v", v)
					}
				}
				for _, ch := range []string{"general", "other", "__none__"} {
					call("chat_list_messages", map[string]any{"channel_id": ch}, wanted[ch])
				}
				var ticket string
				if route == "rpc" {
					ticket, _ = call("ws_create_ticket", nil, true)["ticket"].(string)
				} else {
					req, err := http.NewRequest(http.MethodPost, ts.URL+"/api/mcp/ws-ticket", nil)
					if err != nil {
						t.Fatal(err)
					}
					req.Header.Set("Authorization", "Bearer "+key)
					res, err := client.Do(req)
					if err != nil {
						t.Fatal(err)
					}
					defer res.Body.Close()
					if res.StatusCode != http.StatusCreated {
						t.Fatalf("ticket status: %d", res.StatusCode)
					}
					var out struct {
						Ticket string `json:"ticket"`
					}
					if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
						t.Fatal(err)
					}
					ticket = out.Ticket
				}
				if ticket == "" {
					t.Fatal("missing ticket")
				}
				ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
				defer cancel()
				conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(ts.URL, "http")+"/ws?ticket="+ticket, nil)
				if err != nil {
					t.Fatal(err)
				}
				defer conn.CloseNow()
				write := func(v any) {
					t.Helper()
					b, err := json.Marshal(v)
					if err != nil {
						t.Fatal(err)
					}
					if err := conn.Write(ctx, websocket.MessageText, b); err != nil {
						t.Fatal(err)
					}
				}
				type event struct {
					Type    string         `json:"t"`
					ID      string         `json:"id"`
					Payload map[string]any `json:"payload"`
				}
				barrier := func(id string) []event {
					t.Helper()
					write(map[string]any{"t": "ping", "id": id})
					var events []event
					for {
						_, raw, err := conn.Read(ctx)
						if err != nil {
							t.Fatal(err)
						}
						var ev event
						if err := json.Unmarshal(raw, &ev); err != nil {
							t.Fatal(err)
						}
						if ev.Type == "pong" && ev.ID == id {
							return events
						}
						events = append(events, ev)
					}
				}
				barrier("initial-barrier")
				// Real socket delivery of a channel event, independent of the inbound path.
				for _, ch := range []string{"general", "other", "__none__"} {
					if !srv.hub.BroadcastChannelEvent(ch, "msg.new", map[string]any{"channel_id": ch, "message_id": "fixture-event-" + ch}, "") {
						t.Fatal("broadcast failed")
					}
				}
				seen := map[string]int{}
				for _, ev := range barrier("outbound-barrier") {
					if ev.Type == "msg.new" {
						seen[ev.Payload["channel_id"].(string)]++
					}
				}
				for _, ch := range []string{"general", "other", "__none__"} {
					count := 0
					if wanted[ch] {
						count = 1
					}
					if seen[ch] != count {
						t.Errorf("outbound channel %q count=%d want=%d", ch, seen[ch], count)
					}
				}
				for i, ch := range []string{"general", "other", "__none__"} {
					id := fmt.Sprintf("grant-send-%d", i)
					write(map[string]any{"t": "msg.send", "id": id, "payload": map[string]any{"message_id": id, "channel_id": ch, "key_epoch": 1, "ciphertext": "fixture", "nonce": "nonce"}})
					accepted, rejected, published := 0, 0, 0
					for _, ev := range barrier(fmt.Sprintf("send-barrier-%d", i)) {
						if ev.ID == id {
							if ev.Type == "msg.accepted" {
								accepted++
							}
							if ev.Type == "msg.rejected" && ev.Payload["reason"] == "forbidden" {
								rejected++
							}
						}
						if ev.Type == "msg.new" && ev.Payload["message_id"] == id {
							published++
						}
					}
					msg, err := srv.store.GetMessageByID(id)
					if wanted[ch] {
						if accepted != 1 || rejected != 0 || published != 1 || err != nil || msg.ChannelID != ch || msg.SenderUserID != bot.UserID {
							t.Errorf("allowed send %q ack=%d rejected=%d events=%d message=%+v err=%v", ch, accepted, rejected, published, msg, err)
						}
					} else {
						if accepted != 0 || rejected != 1 || published != 0 || err != store.ErrNotFound {
							t.Errorf("denied send %q ack=%d rejected=%d events=%d message=%+v err=%v", ch, accepted, rejected, published, msg, err)
						}
					}
				}
			})
		}
	}
}
