package mcp

import (
	"context"
	"fmt"
	"testing"
	"time"

	"hypercord/server/internal/store"
)

func TestAdmittedMCPReadCursorRechecksAuthority(t *testing.T) {
	for _, existing := range []bool{false, true} {
		for _, mode := range []string{"personal", "bot"} {
			for _, change := range []string{"revoked", "expired", "hash", "owner", "scope", "channel", "store_error", "disabled", "bot_scope", "bot_channel", "bot_device", "demoted"} {
				if mode == "personal" && (change == "bot_scope" || change == "bot_channel" || change == "bot_device") {
					continue
				}
				if mode == "bot" && (change == "demoted") {
					continue
				}
				t.Run(fmt.Sprintf("existing_%t/%s/%s", existing, mode, change), func(t *testing.T) {
					env := newTestEnv(t, nil)
					role := "admin"

					createUser(t, env.store, "actor", "actor", role)
					createUser(t, env.store, "peer", "peer", "admin")
					if err := env.store.CreateChannelWithACL(store.Channel{ChannelID: "other", Name: "other", CreatedBy: "peer", CreatedAt: 1}); err != nil {
						t.Fatal(err)
					}
					var raw string
					var bot store.Bot
					var err error
					if mode == "bot" {
						bot, raw, err = env.srv.CreateBot("actor", CreateBotParams{Username: "readfixture"})
					} else {
						_, raw, err = env.srv.CreateMCPKeyForUser("peer", "actor", "read-fixture", []string{ScopeChatWrite}, "", nil, 0)
					}
					if err != nil {
						t.Fatal(err)
					}
					actor, err := env.srv.AuthenticateKey(raw)
					if err != nil {
						t.Fatal(err)
					}
					mark := env.srv.tools["chat_mark_read"].Handler
					seed := func(id, ch string) int64 {
						t.Helper()
						seq, _, err := env.store.InsertMessageForUser(store.Message{MessageID: id, ChannelID: ch, SenderUserID: "peer", SenderDeviceID: "historical-device", KeyEpoch: 1, Ciphertext: "fixture", Nonce: "nonce", CreatedAt: 1}, "admin")
						if err != nil {
							t.Fatal(err)
						}
						return seq
					}
					first := seed("first", "general")
					second := seed("second", "general")
					foreign := seed("foreign", "other")
					mutate := func(seq int64) (any, error) {
						return mark(context.Background(), actor, map[string]any{"channel_id": "general", "up_to_seq": float64(seq)})
					}
					check := func(want int64, exists bool) {
						t.Helper()
						reads, err := env.store.ListChannelReads("general")
						if err != nil {
							t.Fatal(err)
						}
						got, ok := reads[actor.UserID]
						if got != want || ok != exists || reads["peer"] != second {
							t.Errorf("cursor state: %v want actor=%d/%t peer=%d", reads, want, exists, second)
						}
					}
					if _, err := env.store.UpsertChannelReadForUser("general", "peer", "admin", second); err != nil {
						t.Fatal(err)
					}
					if existing {
						if got, err := mutate(first); err != nil || got.(map[string]any)["up_to_seq"] != first {
							t.Fatalf("positive read: %v %v", got, err)
						}
						check(first, true)
					} else {
						check(0, false)
					}
					if got, err := mutate(foreign); err == nil || got != nil {
						t.Fatalf("foreign sequence accepted: %v %v", got, err)
					}
					switch change {
					case "revoked":
						err = env.store.RevokeMCPAPIKey(actor.KeyID, time.Now().Unix())
					case "expired":
						_, err = env.store.DB.Exec("UPDATE mcp_api_keys SET expires_at=1 WHERE key_id=?", actor.KeyID)
					case "hash":
						_, err = env.store.DB.Exec("UPDATE mcp_api_keys SET key_hash='replacement-fixture' WHERE key_id=?", actor.KeyID)
					case "owner":
						_, err = env.store.DB.Exec("UPDATE mcp_api_keys SET owner_user_id='peer' WHERE key_id=?", actor.KeyID)
					case "scope":
						_, err = env.store.DB.Exec("UPDATE mcp_api_keys SET scopes_json='[]' WHERE key_id=?", actor.KeyID)
					case "channel":
						_, err = env.store.DB.Exec("UPDATE mcp_api_keys SET allowed_channels_json='[\"other\"]' WHERE key_id=?", actor.KeyID)
					case "store_error":
						_, err = env.store.DB.Exec("ALTER TABLE mcp_api_keys RENAME TO mcp_keys_unavailable")
					case "disabled":
						err = env.store.DisableUser(actor.UserID)

					case "bot_scope":
						v := []string{}
						_, err = env.store.UpdateBot(bot.BotID, store.BotPatch{Scopes: &v}, time.Now().Unix())
					case "bot_channel":
						v := []string{"other"}
						_, err = env.store.UpdateBot(bot.BotID, store.BotPatch{AllowedChannels: &v}, time.Now().Unix())
					case "bot_device":
						err = env.store.RevokeDevice(bot.UserID, "bot-"+bot.BotID)
					case "demoted":
						err = env.store.UpdateUserRole(actor.UserID, "member")
					}
					if err != nil {
						t.Fatal(err)
					}
					if result, err := mutate(second); err == nil || result != nil {
						t.Errorf("unauthorized cursor: %v %v", result, err)
					}
					if existing {
						check(first, true)
						if result, err := mutate(first); err == nil || result != nil {
							t.Errorf("unauthorized stale cursor: %v %v", result, err)
						}
						check(first, true)
					} else {
						check(0, false)
					}

				})
			}
		}
	}
}
