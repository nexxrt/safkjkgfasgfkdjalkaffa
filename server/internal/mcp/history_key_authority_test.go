package mcp

import (
	"context"
	"fmt"
	"testing"
	"time"

	"hypercord/server/internal/store"
)

func TestAdmittedMCPHistoryRechecksAuthority(t *testing.T) {
	for _, forward := range []bool{false, true} {
		for _, mode := range []string{"personal", "bot"} {
			for _, change := range []string{"revoked", "expired", "hash", "owner", "scope", "channel", "store_error", "disabled", "bot_scope", "bot_channel", "bot_device", "demoted"} {
				if mode == "personal" && (change == "bot_scope" || change == "bot_channel" || change == "bot_device") {
					continue
				}
				if mode == "bot" && (change == "demoted") {
					continue
				}
				t.Run(fmt.Sprintf("forward_%t/%s/%s", forward, mode, change), func(t *testing.T) {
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
						bot, raw, err = env.srv.CreateBot("actor", CreateBotParams{Username: "historyfixture", Scopes: []string{ScopeChatRead}})
					} else {
						_, raw, err = env.srv.CreateMCPKeyForUser("peer", "actor", "history-fixture", []string{ScopeChatRead}, "", nil, 0)
					}
					if err != nil {
						t.Fatal(err)
					}
					actor, err := env.srv.AuthenticateKey(raw)
					if err != nil {
						t.Fatal(err)
					}
					list := env.srv.tools["chat_list_messages"].Handler
					seed := func(id, ch string) int64 {
						t.Helper()
						seq, _, err := env.store.InsertMessageForUser(store.Message{MessageID: id, ChannelID: ch, SenderUserID: "peer", SenderDeviceID: "historical-device", KeyEpoch: 1, Ciphertext: "fixture", Nonce: "nonce", CreatedAt: 1}, "admin")
						if err != nil {
							t.Fatal(err)
						}
						return seq
					}
					first := seed("first", "general")
					seed("foreign", "other")
					second := seed("second", "general")
					if _, err := env.store.UpsertChannelReadForUser("general", "peer", "admin", second); err != nil {
						t.Fatal(err)
					}
					if got, err := env.store.ToggleReactionForUser("second", "peer", "admin", "fixture"); err != nil || !got {
						t.Fatalf("reaction: %t %v", got, err)
					}
					read := func() (any, error) {
						args := map[string]any{"channel_id": "general", "limit": float64(1)}
						if forward {
							args["after_seq"] = float64(first)
						}
						return list(context.Background(), actor, args)
					}
					got, err := read()
					if err != nil {
						t.Fatal(err)
					}
					page := got.(map[string]any)
					msgs := page["messages"].([]store.Message)
					if len(msgs) != 1 || msgs[0].MessageID != "second" || len(msgs[0].Reactions) != 1 || page["read_states"].(map[string]int64)["peer"] != second || page["has_more"] != !forward {
						t.Fatalf("positive page: %+v", page)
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
						_, err = env.store.DB.Exec("UPDATE mcp_api_keys SET scopes_json='[\"chat:write\"]' WHERE key_id=?", actor.KeyID)
					case "channel":
						_, err = env.store.DB.Exec("UPDATE mcp_api_keys SET allowed_channels_json='[\"other\"]' WHERE key_id=?", actor.KeyID)
					case "store_error":
						_, err = env.store.DB.Exec("ALTER TABLE mcp_api_keys RENAME TO mcp_keys_unavailable")
					case "disabled":
						err = env.store.DisableUser(actor.UserID)

					case "bot_scope":
						v := []string{ScopeChatWrite}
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
					if result, err := read(); err == nil || result != nil {
						t.Errorf("unauthorized history: %v %v", result, err)
					}

				})
			}
		}
	}
}
