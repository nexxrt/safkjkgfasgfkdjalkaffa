package ws

import (
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"hypercord/server/internal/store"
)

func TestAdmittedMCPMessageRechecksCommitAuthority(t *testing.T) {
	for _, mode := range []string{"personal", "bot"} {
		for _, change := range []string{"unchanged", "revoked", "expired", "hash", "owner", "scope", "channel", "role", "bot_disabled", "bot_device", "bot_scope", "bot_channel", "storage_error", "missing_binding", "wrong_binding", "wrong_device"} {
			if mode == "personal" && strings.HasPrefix(change, "bot_") {
				continue
			}
			if mode == "bot" && change == "role" {
				continue
			}
			t.Run(mode+"/"+change, func(t *testing.T) {
				st, err := store.Open(t.TempDir())
				if err != nil {
					t.Fatal(err)
				}
				defer st.Close()
				user := func(id, role string) store.User {
					return store.User{UserID: id, Username: id, Role: role, KdfSalt: "fixture", AuthPubkey: make([]byte, 32), IdentityPubkey: make([]byte, 32), EncKeyBundle: "fixture", CreatedAt: 1, IsBot: role == "bot"}
				}
				device := func(id, userID string) store.Device {
					return store.Device{DeviceID: id, UserID: userID, CreatedAt: 1, LastSeenAt: 1}
				}
				for _, id := range []string{"actor", "peer"} {
					if err := st.CreateUserAndDevice(user(id, "admin"), device(id+"-device", id), nil); err != nil {
						t.Fatal(err)
					}
				}
				if err := st.CreateChannelWithACL(store.Channel{ChannelID: "other", Name: "other", CreatedBy: "actor", CreatedAt: 1}); err != nil {
					t.Fatal(err)
				}
				scopes := []string{"chat:read", "chat:write"}
				key := store.MCPAPIKey{KeyID: "fixture-key", KeyHash: "fixture-hash", Name: "fixture", OwnerUserID: "actor", CreatedBy: "actor", Scopes: scopes, CreatedAt: 1}
				senderID, deviceID, role := "actor", "mcp-"+key.KeyID, "admin"
				botID := ""
				if mode == "bot" {
					botID = "fixture-bot"
					senderID = "bot-user"
					deviceID = "bot-" + botID
					role = "bot"
					key.OwnerUserID = senderID
					key.BotID = botID
					bot := store.Bot{BotID: botID, UserID: senderID, OwnerUserID: "actor", Enabled: true, Scopes: scopes, CreatedAt: 1, UpdatedAt: 1}
					err = st.CreateBotAtomic(2, user(senderID, role), device(deviceID, senderID), bot, key)
				} else {
					err = st.CreateMCPAPIKey(key)
				}
				if err != nil {
					t.Fatal(err)
				}
				hub := NewHub(st, slog.Default())
				sender := &Client{UserID: senderID, DeviceID: deviceID, Role: role, MCPKeyID: key.KeyID, Scopes: normalizedGrantMap(scopes), Send: make(chan outboundFrame, 16), mcpAuthority: store.MCPMessageAuthority{KeyID: key.KeyID, KeyHash: key.KeyHash, BotID: botID}}
				sender.validateMCPLive = func() ([]string, []string, error) { return scopes, nil, nil }
				peer := &Client{UserID: "peer", DeviceID: "peer-device", Role: "admin", Send: make(chan outboundFrame, 16)}
				hub.clients[sender.DeviceID] = sender
				hub.clients[peer.DeviceID] = peer
				env := func(id string) Envelope {
					b, err := json.Marshal(map[string]any{"message_id": id, "channel_id": "general", "key_epoch": 1, "ciphertext": "fixture", "nonce": "nonce"})
					if err != nil {
						t.Fatal(err)
					}
					return Envelope{Type: "msg.send", ID: id, Payload: b}
				}
				expect := func(c *Client, typ, id string) {
					t.Helper()
					ev := readHubTestEnvelope(t, c.Send)
					if ev.Type != typ || (id != "" && ev.ID != id) {
						t.Errorf("result=%s %s want=%s %s", ev.Type, ev.ID, typ, id)
					}
				}
				noEvents := func(c *Client) {
					t.Helper()
					for len(c.Send) > 0 {
						t.Errorf("unexpected event: %s", (<-c.Send).payload)
					}
				}
				hub.handleMessage(sender, env("before"))
				expect(sender, "msg.new", "")
				expect(sender, "msg.accepted", "before")
				expect(peer, "msg.new", "")
				original, err := st.GetMessageByID("before")
				if err != nil {
					t.Fatal(err)
				}
				hub.handleMessage(sender, env("before"))
				expect(sender, "msg.accepted", "before")
				noEvents(sender)
				noEvents(peer)
				// Capture valid persisted authority before changing it, then invoke the
				// real dispatcher as if the socket admission had already succeeded.
				if _, _, err := st.MCPWebSocketGrants(key.KeyID, key.KeyHash, botID, senderID, deviceID, role); err != nil {
					t.Fatal(err)
				}
				update := func(sql string, args ...any) {
					t.Helper()
					args = append(args, key.KeyID)
					if _, err := st.DB.Exec(sql, args...); err != nil {
						t.Fatal(err)
					}
				}
				switch change {
				case "unchanged":
				case "revoked":
					err = st.RevokeMCPAPIKey(key.KeyID, time.Now().Unix())
				case "expired":
					update("UPDATE mcp_api_keys SET expires_at=1 WHERE key_id=?")
				case "hash":
					update("UPDATE mcp_api_keys SET key_hash='replacement-fixture' WHERE key_id=?")
				case "owner":
					update("UPDATE mcp_api_keys SET owner_user_id='peer' WHERE key_id=?")
				case "scope":
					update("UPDATE mcp_api_keys SET scopes_json=? WHERE key_id=?", `["chat:read"]`)
				case "channel":
					update("UPDATE mcp_api_keys SET allowed_channels_json=? WHERE key_id=?", `["other"]`)
				case "role":
					err = st.UpdateUserRole(senderID, "member")
				case "bot_disabled":
					v := false
					_, err = st.UpdateBot(botID, store.BotPatch{Enabled: &v}, 1)
				case "bot_device":
					err = st.RevokeDevice(senderID, deviceID)
				case "bot_scope":
					v := []string{"chat:read"}
					_, err = st.UpdateBot(botID, store.BotPatch{Scopes: &v}, 1)
				case "bot_channel":
					v := []string{"other"}
					_, err = st.UpdateBot(botID, store.BotPatch{AllowedChannels: &v}, 1)
				case "storage_error":
					_, err = st.DB.Exec("ALTER TABLE mcp_api_keys RENAME TO unavailable_keys")
				case "missing_binding":
					sender.mcpAuthority = store.MCPMessageAuthority{}
				case "wrong_binding":
					sender.mcpAuthority.KeyID = "other-key"
				case "wrong_device":
					// A non-assigned device cannot become the WebSocket sender. The
					// personal case even owns an active device with that ID.
					if mode == "personal" {
						deviceID = senderID + "-device"
					} else {
						deviceID = "other-device"
					}
					delete(hub.clients, sender.DeviceID)
					sender.DeviceID = deviceID
					hub.clients[sender.DeviceID] = sender
				}
				if err != nil {
					t.Fatal(err)
				}
				hub.handleMessage(sender, env("after"))
				if change == "unchanged" {
					expect(sender, "msg.new", "")
					expect(sender, "msg.accepted", "after")
					expect(peer, "msg.new", "")
					if _, err := st.GetMessageByID("after"); err != nil {
						t.Fatal(err)
					}
					hub.handleMessage(sender, env("before"))
					expect(sender, "msg.accepted", "before")
				} else {
					want, reason := "msg.rejected", "forbidden"
					if change == "storage_error" {
						want, reason = "msg.uncertain", "storage_error"
					}
					denied := func(id string) {
						t.Helper()
						ev := readHubTestEnvelope(t, sender.Send)
						var body struct {
							Reason string `json:"reason"`
						}
						if err := json.Unmarshal(ev.Payload, &body); err != nil {
							t.Errorf("invalid result payload: %v", err)
						}
						if ev.Type != want || ev.ID != id || body.Reason != reason {
							t.Errorf("result %s %s %q want %s %s %s", ev.Type, ev.ID, body.Reason, want, id, reason)
						}
					}
					denied("after")
					noEvents(sender)
					noEvents(peer)
					if _, err := st.GetMessageByID("after"); !errors.Is(err, store.ErrNotFound) {
						t.Errorf("denied send persisted: %v", err)
					}
					hub.handleMessage(sender, env("before"))
					denied("before")
				}
				noEvents(sender)
				noEvents(peer)
				got, err := st.GetMessageByID("before")
				if err != nil || got.Seq != original.Seq || got.Ciphertext != original.Ciphertext {
					t.Errorf("original changed: %v", err)
				}
			})
		}
	}
}
