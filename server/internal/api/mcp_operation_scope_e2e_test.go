package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"hypercord/server/internal/mcp"
	"hypercord/server/internal/store"
)

func TestMCPBotOperationScopeOverHTTP(t *testing.T) {
	for _, route := range []string{"rest", "rpc"} {
		for _, tc := range []struct {
			name               string
			scopes             []string
			read, users, write bool
		}{
			{"empty", []string{}, false, false, false},
			{"disjoint", []string{mcp.ScopeFilesRead}, false, false, false},
			{"read_only", []string{mcp.ScopeChatRead}, true, false, false},
			{"users_only", []string{mcp.ScopeUsersRead}, false, true, false},
			{"unchanged", []string{mcp.ScopeChatRead, mcp.ScopeChatWrite, mcp.ScopeUsersRead}, true, true, true},
		} {
			t.Run(route+"/"+tc.name, func(t *testing.T) {
				srv, router := newTestServer(t, 3)
				_ = createTestSession(t, srv, "scope-observer", "admin")
				admin, err := srv.store.GetUserByUsername("scope-observer")
				if err != nil {
					t.Fatal(err)
				}
				bot, key, err := srv.mcp.CreateBot(admin.UserID, mcp.CreateBotParams{Username: "scopebot", Scopes: []string{mcp.ScopeChatRead, mcp.ScopeChatWrite, mcp.ScopeUsersRead}})
				if err != nil {
					t.Fatal(err)
				}
				if _, err := srv.store.UpdateBot(bot.BotID, store.BotPatch{Scopes: &tc.scopes}, time.Now().Unix()); err != nil {
					t.Fatal(err)
				}
				ts := httptest.NewServer(router)
				defer ts.Close()
				client := &http.Client{Timeout: 5 * time.Second}
				rpc := func(method string, params any) (map[string]any, bool) {
					t.Helper()
					raw, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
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
						Error  any            `json:"error"`
						Result map[string]any `json:"result"`
					}
					if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
						t.Fatal(err)
					}
					return out.Result, res.StatusCode == http.StatusOK && out.Error == nil && out.Result != nil && out.Result["isError"] != true
				}
				call := func(tool string, args map[string]any, want bool) map[string]any {
					t.Helper()
					result, ok := rpc("tools/call", map[string]any{"name": tool, "arguments": args})
					if ok != want {
						t.Errorf("%s success=%t want=%t", tool, ok, want)
					}
					if !ok {
						return nil
					}
					content, ok := result["content"].([]any)
					if !ok || len(content) != 1 {
						t.Fatalf("invalid result shape: %v", result)
					}
					var v map[string]any
					if err := json.Unmarshal([]byte(content[0].(map[string]any)["text"].(string)), &v); err != nil {
						t.Fatal(err)
					}
					return v
				}
				listing, ok := rpc("tools/list", nil)
				if !ok {
					t.Fatal("tools/list failed")
				}
				tools := map[string]bool{}
				for _, v := range listing["tools"].([]any) {
					tools[v.(map[string]any)["name"].(string)] = true
				}
				for name, want := range map[string]bool{"users_list": tc.users, "chat_list_messages": tc.read, "chat_send_message": tc.write, "mcp_whoami": true} {
					if tools[name] != want {
						t.Errorf("tool visibility %s=%t want=%t", name, tools[name], want)
					}
				}
				who := call("mcp_whoami", nil, true)
				scopes := map[string]bool{}
				for _, v := range who["scopes"].([]any) {
					scopes[v.(string)] = true
				}
				for name, want := range map[string]bool{mcp.ScopeUsersRead: tc.users, mcp.ScopeChatRead: tc.read, mcp.ScopeChatWrite: tc.write, mcp.ScopeFilesRead: false} {
					if scopes[name] != want {
						t.Errorf("diagnostic scope %s=%t want=%t", name, scopes[name], want)
					}
				}
				call("users_list", nil, tc.users)
				call("chat_list_messages", map[string]any{"channel_id": "general"}, tc.read)
				wantTicket := tc.read || tc.users
				var ticket string
				if route == "rpc" {
					result := call("ws_create_ticket", nil, wantTicket)
					ticket, _ = result["ticket"].(string)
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
					wantStatus := http.StatusForbidden
					if wantTicket {
						wantStatus = http.StatusCreated
					}
					if res.StatusCode != wantStatus {
						t.Errorf("ticket status=%d want=%d", res.StatusCode, wantStatus)
					}
					if res.StatusCode == http.StatusCreated {
						var out struct {
							Ticket string `json:"ticket"`
						}
						if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
							t.Fatal(err)
						}
						ticket = out.Ticket
					}
				}
				if !wantTicket {
					if ticket != "" {
						t.Error("unexpected ticket")
					}
					return
				}
				if ticket == "" {
					t.Fatal("missing permitted ticket")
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
						_, b, err := conn.Read(ctx)
						if err != nil {
							t.Fatal(err)
						}
						var ev event
						if err := json.Unmarshal(b, &ev); err != nil {
							t.Fatal(err)
						}
						if ev.Type == "pong" && ev.ID == id {
							return events
						}
						events = append(events, ev)
					}
				}
				barrier("ready")
				if !srv.hub.BroadcastChannelEvent("general", "msg.new", map[string]any{"channel_id": "general", "message_id": "scope-event"}, "") {
					t.Fatal("broadcast failed")
				}
				received := false
				for _, ev := range barrier("outbound") {
					if ev.Type == "msg.new" && ev.Payload["message_id"] == "scope-event" {
						received = true
					}
				}
				if received != tc.read {
					t.Errorf("chat event=%t want=%t", received, tc.read)
				}
				write(map[string]any{"t": "msg.send", "id": "scope-send", "payload": map[string]any{"message_id": "scope-send", "channel_id": "general", "key_epoch": 1, "ciphertext": "fixture", "nonce": "nonce"}})
				accepted, rejected := false, false
				for _, ev := range barrier("inbound") {
					if ev.ID == "scope-send" {
						accepted = accepted || ev.Type == "msg.accepted"
						rejected = rejected || (ev.Type == "msg.rejected" && ev.Payload["reason"] == "forbidden")
					}
				}
				msg, err := srv.store.GetMessageByID("scope-send")
				if tc.write {
					if !accepted || rejected || err != nil || msg.SenderUserID != bot.UserID {
						t.Errorf("permitted write ack=%t denied=%t err=%v", accepted, rejected, err)
					}
				} else {
					if accepted || !rejected || err != store.ErrNotFound {
						t.Errorf("denied write ack=%t denied=%t err=%v", accepted, rejected, err)
					}
				}
			})
		}
	}
}
