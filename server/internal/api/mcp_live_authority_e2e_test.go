package api

import (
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

func TestMCPEstablishedWebSocketAuthority(t *testing.T) {
	for _, direction := range []string{"inbound", "outbound"} {
		for _, mode := range []string{"personal", "bot"} {
			for _, change := range []string{"unchanged", "revoked", "expired", "hash", "owner", "disabled", "role", "scope_narrow", "channel_narrow", "scope_expand", "channel_expand", "bot_disabled", "bot_device", "bot_scope", "bot_channel", "storage_error"} {
				if mode == "personal" && strings.HasPrefix(change, "bot_") {
					continue
				}
				if mode == "bot" && change == "role" {
					continue
				}
				t.Run(direction+"/"+mode+"/"+change, func(t *testing.T) {
					srv, router := newTestServer(t, 5)
					_ = createTestSession(t, srv, "live-owner", "admin")
					_ = createTestSession(t, srv, "live-peer", "admin")
					owner, err := srv.store.GetUserByUsername("live-owner")
					if err != nil {
						t.Fatal(err)
					}
					peer, err := srv.store.GetUserByUsername("live-peer")
					if err != nil {
						t.Fatal(err)
					}
					if err := srv.store.CreateChannelWithACL(store.Channel{ChannelID: "other", Name: "other", CreatedBy: owner.UserID, CreatedAt: 1}); err != nil {
						t.Fatal(err)
					}
					scopes := []string{mcp.ScopeChatRead, mcp.ScopeChatWrite}
					var channels []string
					if change == "channel_expand" {
						channels = []string{"general"}
					}
					var raw string
					var bot store.Bot
					if mode == "personal" {
						_, raw, err = srv.mcp.CreateMCPKeyForUser(owner.UserID, owner.UserID, "live-fixture", scopes, "", channels, 0)
					} else {
						bot, raw, err = srv.mcp.CreateBot(owner.UserID, mcp.CreateBotParams{Username: "livebot", Scopes: scopes, AllowedChannels: channels})
					}
					if err != nil {
						t.Fatal(err)
					}
					actor, err := srv.mcp.AuthenticateKey(raw)
					if err != nil {
						t.Fatal(err)
					}
					ts := httptest.NewServer(router)
					defer ts.Close()
					ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
					defer cancel()
					req, err := http.NewRequestWithContext(ctx, http.MethodPost, ts.URL+"/api/mcp/ws-ticket", nil)
					if err != nil {
						t.Fatal(err)
					}
					req.Header.Set("Authorization", "Bearer "+raw)
					resp, err := http.DefaultClient.Do(req)
					if err != nil {
						t.Fatal(err)
					}
					var out struct {
						Ticket string `json:"ticket"`
					}
					err = json.NewDecoder(resp.Body).Decode(&out)
					resp.Body.Close()
					if err != nil || resp.StatusCode != http.StatusCreated || out.Ticket == "" {
						t.Fatalf("ticket status=%d err=%v", resp.StatusCode, err)
					}
					conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(ts.URL, "http")+"/ws?ticket="+out.Ticket, nil)
					if err != nil {
						t.Fatal(err)
					}
					defer conn.CloseNow()
					type event struct {
						Type    string         `json:"t"`
						ID      string         `json:"id"`
						Payload map[string]any `json:"payload"`
					}
					write := func(v any) error {
						b, err := json.Marshal(v)
						if err != nil {
							return err
						}
						return conn.Write(ctx, websocket.MessageText, b)
					}
					read := func() (event, error) {
						var ev event
						_, b, err := conn.Read(ctx)
						if err == nil {
							err = json.Unmarshal(b, &ev)
						}
						return ev, err
					}
					if err := write(map[string]any{"t": "ping", "id": "ready"}); err != nil {
						t.Fatal(err)
					}
					for {
						ev, err := read()
						if err != nil {
							t.Fatal(err)
						}
						if ev.Type == "pong" && ev.ID == "ready" {
							break
						}
					}
					// Commit changes only after the actual socket has responded, bypassing
					// management-side disconnect effects to exercise the use-time fence.
					deny := true
					update := func(sql string, args ...any) {
						t.Helper()
						args = append(args, actor.KeyID)
						if _, err := srv.store.DB.Exec(sql, args...); err != nil {
							t.Fatal(err)
						}
					}
					switch change {
					case "unchanged":
						deny = false
					case "revoked":
						err = srv.store.RevokeMCPAPIKey(actor.KeyID, time.Now().Unix())
					case "expired":
						update("UPDATE mcp_api_keys SET expires_at=1 WHERE key_id=?")
					case "hash":
						update("UPDATE mcp_api_keys SET key_hash='replacement-fixture' WHERE key_id=?")
					case "owner":
						update("UPDATE mcp_api_keys SET owner_user_id=? WHERE key_id=?", peer.UserID)
					case "disabled":
						err = srv.store.DisableUser(actor.UserID)
					case "role":
						err = srv.store.UpdateUserRole(actor.UserID, "member")
					case "scope_narrow":
						update("UPDATE mcp_api_keys SET scopes_json=? WHERE key_id=?", `["chat:read"]`)
					case "channel_narrow":
						update("UPDATE mcp_api_keys SET allowed_channels_json=? WHERE key_id=?", `["other"]`)
					case "scope_expand":
						deny = false
						update("UPDATE mcp_api_keys SET scopes_json=? WHERE key_id=?", `["chat:read","chat:write","users:read"]`)
						if mode == "bot" {
							v := []string{mcp.ScopeChatRead, mcp.ScopeChatWrite, mcp.ScopeUsersRead}
							_, err = srv.store.UpdateBot(bot.BotID, store.BotPatch{Scopes: &v}, 1)
						}
					case "channel_expand":
						deny = false
						update("UPDATE mcp_api_keys SET allowed_channels_json='[]' WHERE key_id=?")
						if mode == "bot" {
							v := []string{}
							_, err = srv.store.UpdateBot(bot.BotID, store.BotPatch{AllowedChannels: &v}, 1)
						}
					case "bot_disabled":
						v := false
						_, err = srv.store.UpdateBot(bot.BotID, store.BotPatch{Enabled: &v}, 1)
					case "bot_device":
						err = srv.store.RevokeDevice(bot.UserID, actor.DeviceID)
					case "bot_scope":
						v := []string{mcp.ScopeChatRead}
						_, err = srv.store.UpdateBot(bot.BotID, store.BotPatch{Scopes: &v}, 1)
					case "bot_channel":
						v := []string{"other"}
						_, err = srv.store.UpdateBot(bot.BotID, store.BotPatch{AllowedChannels: &v}, 1)
					case "storage_error":
						_, err = srv.store.DB.Exec("ALTER TABLE mcp_api_keys RENAME TO unavailable_keys")
					}
					if err != nil {
						t.Fatal(err)
					}
					if direction == "inbound" {
						// The write is still permitted by the admitted scope. Verify persistent
						// state even if the server closes before acknowledging the operation.
						err = write(map[string]any{"t": "msg.send", "id": "live-send", "payload": map[string]any{"message_id": "live-send", "channel_id": "general", "key_epoch": 1, "ciphertext": "fixture", "nonce": "nonce"}})
						if err != nil && !deny {
							t.Fatal(err)
						}
						if deny {
							for {
								ev, e := read()
								if e != nil {
									if websocket.CloseStatus(e) != websocket.StatusPolicyViolation {
										t.Errorf("wrong close: %v", e)
									}
									break
								}
								t.Errorf("unexpected frame after authority change: %s", ev.Type)
								if ev.Type == "msg.accepted" || ev.Type == "msg.rejected" {
									break
								}
							}
							if _, e := srv.store.GetMessageByID("live-send"); e != store.ErrNotFound {
								t.Errorf("denied send persisted or storage error: %v", e)
							}
						} else {
							for {
								ev, e := read()
								if e != nil {
									t.Fatal(e)
								}
								if ev.Type == "msg.accepted" && ev.ID == "live-send" {
									break
								}
							}
							msg, e := srv.store.GetMessageByID("live-send")
							if e != nil || msg.SenderUserID != actor.UserID {
								t.Fatalf("allowed send: %v", e)
							}
						}
					} else {
						// A direct device event exercises the final socket write fence even
						// when a changed user ACL would suppress a channel broadcast earlier.
						payload := map[string]any{"channel_id": "general", "message_id": "live-event"}
						if change == "scope_narrow" || change == "channel_narrow" || change == "bot_scope" || change == "bot_channel" || !deny {
							if !srv.hub.BroadcastChannelEvent("general", "msg.new", payload, "") {
								t.Fatal("broadcast failed")
							}
						} else {
							srv.hub.SendToDevice(actor.DeviceID, "msg.new", payload)
						}
						ev, e := read()
						if deny {
							if websocket.CloseStatus(e) != websocket.StatusPolicyViolation {
								t.Errorf("outbound authority change delivered %s or wrong close: %v", ev.Type, e)
							}
						} else if e != nil || ev.Type != "msg.new" || ev.Payload["message_id"] != "live-event" {
							t.Errorf("allowed event: %+v %v", ev, e)
						}
					}
					if !deny && (change == "channel_expand" || change == "scope_expand") {
						if change == "channel_expand" {
							if !srv.hub.BroadcastChannelEvent("other", "msg.new", map[string]any{"channel_id": "other", "message_id": "outside"}, "") {
								t.Fatal("broadcast failed")
							}
						} else {
							srv.hub.BroadcastEvent("user.profile", map[string]any{"user_id": "outside"}, "")
						}
						if err := write(map[string]any{"t": "ping", "id": "ceiling"}); err != nil {
							t.Fatal(err)
						}
						for {
							ev, e := read()
							if e != nil {
								t.Fatal(e)
							}
							if (ev.Type == "msg.new" && ev.Payload["message_id"] == "outside") || (ev.Type == "user.profile" && ev.Payload["user_id"] == "outside") {
								t.Error("grant expanded")
							}
							if ev.Type == "pong" && ev.ID == "ceiling" {
								break
							}
						}
					}
				})
			}
		}
	}
}
