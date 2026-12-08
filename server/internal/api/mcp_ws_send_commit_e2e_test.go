package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"hypercord/server/internal/mcp"
	"hypercord/server/internal/store"
)

func TestMCPWebSocketSendCommitAuthority(t *testing.T) {
	for _, mode := range []string{"personal", "bot"} {
		for _, retry := range []bool{false, true} {
			for _, change := range []string{"unchanged", "revoked", "expired", "hash", "scope", "channel", "role", "bot_disabled", "bot_device", "bot_scope", "bot_channel", "storage_error"} {
				if mode == "personal" && strings.HasPrefix(change, "bot_") {
					continue
				}
				if mode == "bot" && change == "role" {
					continue
				}
				t.Run(fmt.Sprintf("%s/retry=%t/%s", mode, retry, change), func(t *testing.T) {
					srv, router := newTestServer(t, 5)
					_ = createTestSession(t, srv, "commit-owner", "admin")
					peerToken := createTestSession(t, srv, "commit-peer", "admin")
					owner, err := srv.store.GetUserByUsername("commit-owner")
					if err != nil {
						t.Fatal(err)
					}
					if err := srv.store.CreateChannelWithACL(store.Channel{ChannelID: "other", Name: "other", CreatedBy: owner.UserID, CreatedAt: 1}); err != nil {
						t.Fatal(err)
					}
					scopes := []string{mcp.ScopeChatRead, mcp.ScopeChatWrite}
					var raw string
					var bot store.Bot
					if mode == "personal" {
						_, raw, err = srv.mcp.CreateMCPKeyForUser(owner.UserID, owner.UserID, "commit-fixture", scopes, "", nil, 0)
					} else {
						bot, raw, err = srv.mcp.CreateBot(owner.UserID, mcp.CreateBotParams{Username: "commitbot", Scopes: scopes})
					}
					if err != nil {
						t.Fatal(err)
					}
					actor, err := srv.mcp.AuthenticateKey(raw)
					if err != nil {
						t.Fatal(err)
					}
					var armed atomic.Bool
					arrived, released := make(chan struct{}), make(chan struct{})
					var once sync.Once
					release := func() { once.Do(func() { close(released) }) }
					ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						if r.URL.Path != "/ws" || r.Header.Get("X-Test-Commit-Barrier") != "1" {
							router.ServeHTTP(w, r)
							return
						}
						u, d, role, opts, ok := srv.authenticateWebSocketRequest(r)
						if !ok || opts.ValidateMCPLive == nil {
							w.WriteHeader(http.StatusUnauthorized)
							return
						}
						original := opts.ValidateMCPLive
						opts.ValidateMCPLive = func() ([]string, []string, error) {
							scopes, channels, err := original()
							if err == nil && armed.CompareAndSwap(true, false) {
								close(arrived)
								select {
								case <-released:
								case <-r.Context().Done():
									return nil, nil, r.Context().Err()
								}
							}
							return scopes, channels, err
						}
						srv.hub.HandleWSWithOptions(w, r, u, d, role, opts)
					}))
					defer ts.Close()
					defer release()
					ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
					defer cancel()
					dial := func(path, key string, hold bool) *websocket.Conn {
						t.Helper()
						req, err := http.NewRequestWithContext(ctx, http.MethodPost, ts.URL+path, nil)
						if err != nil {
							t.Fatal(err)
						}
						req.Header.Set("Authorization", "Bearer "+key)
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
						headers := http.Header{}
						if hold {
							headers.Set("X-Test-Commit-Barrier", "1")
						}
						c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(ts.URL, "http")+"/ws?ticket="+out.Ticket, &websocket.DialOptions{HTTPHeader: headers})
						if err != nil {
							t.Fatal(err)
						}
						return c
					}
					observer := dial("/api/ws-ticket", peerToken, false)
					defer observer.CloseNow()
					sender := dial("/api/mcp/ws-ticket", raw, true)
					defer sender.CloseNow()
					type event struct {
						Type    string         `json:"t"`
						ID      string         `json:"id"`
						Payload map[string]any `json:"payload"`
					}
					write := func(c *websocket.Conn, v any) {
						t.Helper()
						b, err := json.Marshal(v)
						if err != nil {
							t.Fatal(err)
						}
						if err := c.Write(ctx, websocket.MessageText, b); err != nil {
							t.Fatal(err)
						}
					}
					read := func(c *websocket.Conn) (event, error) {
						var ev event
						_, b, e := c.Read(ctx)
						if e == nil {
							e = json.Unmarshal(b, &ev)
						}
						return ev, e
					}
					barrier := func(c *websocket.Conn, id string) []event {
						t.Helper()
						write(c, map[string]string{"t": "ping", "id": id})
						var events []event
						for {
							ev, e := read(c)
							if e != nil {
								t.Fatal(e)
							}
							if ev.Type == "pong" && ev.ID == id {
								return events
							}
							events = append(events, ev)
						}
					}
					send := func() {
						write(sender, map[string]any{"t": "msg.send", "id": "commit-message", "payload": map[string]any{"message_id": "commit-message", "channel_id": "general", "key_epoch": 1, "ciphertext": "fixture", "nonce": "nonce"}})
					}
					barrier(observer, "observer-ready")
					barrier(sender, "sender-ready")
					var originalSeq int64
					if retry {
						send()
						for {
							ev, e := read(sender)
							if e != nil {
								t.Fatal(e)
							}
							if ev.Type == "msg.accepted" && ev.ID == "commit-message" {
								break
							}
						}
						msg, e := srv.store.GetMessageByID("commit-message")
						if e != nil {
							t.Fatal(e)
						}
						originalSeq = msg.Seq
						events := barrier(observer, "initial")
						count := 0
						for _, ev := range events {
							if ev.Type == "msg.new" && ev.Payload["message_id"] == "commit-message" {
								count++
							}
						}
						if count != 1 {
							t.Fatalf("initial broadcasts=%d", count)
						}
					}
					// The real admission has completed when arrived is closed. No traffic
					// is queued on this chat-only socket before the test send.
					armed.Store(true)
					send()
					select {
					case <-arrived:
					case <-ctx.Done():
						t.Fatal("admission barrier not reached")
					}
					update := func(sql string, args ...any) {
						t.Helper()
						args = append(args, actor.KeyID)
						if _, e := srv.store.DB.Exec(sql, args...); e != nil {
							t.Fatal(e)
						}
					}
					switch change {
					case "unchanged":
					case "revoked":
						err = srv.store.RevokeMCPAPIKey(actor.KeyID, time.Now().Unix())
					case "expired":
						update("UPDATE mcp_api_keys SET expires_at=1 WHERE key_id=?")
					case "hash":
						update("UPDATE mcp_api_keys SET key_hash='replacement-fixture' WHERE key_id=?")
					case "scope":
						update("UPDATE mcp_api_keys SET scopes_json=? WHERE key_id=?", `["chat:read"]`)
					case "channel":
						update("UPDATE mcp_api_keys SET allowed_channels_json=? WHERE key_id=?", `["other"]`)
					case "role":
						err = srv.store.UpdateUserRole(actor.UserID, "member")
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
					release()
					if change == "unchanged" {
						for {
							ev, e := read(sender)
							if e != nil {
								t.Fatal(e)
							}
							if ev.Type == "msg.accepted" && ev.ID == "commit-message" {
								break
							}
						}
					} else {
						for {
							ev, e := read(sender)
							if e != nil {
								if websocket.CloseStatus(e) != websocket.StatusPolicyViolation {
									t.Errorf("unexpected close: %v", e)
								}
								break
							}
							if ev.Type == "msg.accepted" {
								t.Error("denied send acknowledged")
								break
							}
						}
					}
					msg, e := srv.store.GetMessageByID("commit-message")
					if retry {
						if e != nil || msg.Seq != originalSeq || msg.Ciphertext != "fixture" {
							t.Errorf("retry altered original: %v", e)
						}
					} else if change == "unchanged" {
						if e != nil || msg.SenderUserID != actor.UserID || msg.SenderDeviceID != actor.DeviceID {
							t.Errorf("allowed send not persisted: %v", e)
						}
					} else if e != store.ErrNotFound {
						t.Errorf("denied send persisted or storage error: %v", e)
					}
					events := barrier(observer, "after")
					count := 0
					for _, ev := range events {
						if ev.Type == "msg.new" && ev.Payload["message_id"] == "commit-message" {
							count++
						}
					}
					want := 0
					if !retry && change == "unchanged" {
						want = 1
					}
					if count != want {
						t.Errorf("observer broadcasts=%d want=%d", count, want)
					}
				})
			}
		}
	}
}
