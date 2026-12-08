package mcp

import (
	"bytes"
	"context"
	"fmt"
	"testing"
	"time"

	"hypercord/server/internal/store"
)

func TestAdmittedMCPMessageReactionRechecksAuthority(t *testing.T) {
	for _, active := range []bool{false, true} {
		for _, mode := range []string{"personal", "bot"} {
			for _, change := range []string{"revoked", "expired", "hash", "owner", "scope", "channel", "store_error", "disabled", "bot_scope", "bot_channel", "bot_device", "demoted"} {
				if mode == "personal" && (change == "bot_scope" || change == "bot_channel" || change == "bot_device") {
					continue
				}
				if mode == "bot" && (change == "demoted") {
					continue
				}
				t.Run(fmt.Sprintf("active_%t/%s/%s", active, mode, change), func(t *testing.T) {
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
						bot, raw, err = env.srv.CreateBot("actor", CreateBotParams{Username: "reactfixture"})
					} else {
						_, raw, err = env.srv.CreateMCPKeyForUser("peer", "actor", "react-fixture", []string{ScopeChatWrite}, "", nil, 0)
					}
					if err != nil {
						t.Fatal(err)
					}
					actor, err := env.srv.AuthenticateKey(raw)
					if err != nil {
						t.Fatal(err)
					}
					react := env.srv.tools["chat_toggle_reaction"].Handler
					for _, id := range []string{"control", "target"} {
						_, _, err := env.store.InsertMessageForUser(store.Message{MessageID: id, ChannelID: "general", SenderUserID: "peer", SenderDeviceID: "historical-device", KeyEpoch: 1, Ciphertext: "original", Nonce: "nonce", CreatedAt: 1}, "admin")
						if err != nil {
							t.Fatal(err)
						}
						if got, err := env.store.ToggleReactionForUser(id, "peer", "admin", "👍"); err != nil || !got {
							t.Fatalf("peer seed: %t %v", got, err)
						}
						if !active {
							if got, err := env.store.ToggleReactionForUser(id, actor.UserID, actor.Role, "👍"); err != nil || !got {
								t.Fatalf("actor seed: %t %v", got, err)
							}
						}
					}
					mutate := func(id string) (any, error) {
						return react(context.Background(), actor, map[string]any{"message_id": id, "emoji": "👍"})
					}
					if _, err := mutate("control"); err != nil {
						t.Fatal(err)
					}
					check := func(id string, user string, want bool) {
						t.Helper()
						var count int
						if err := env.store.DB.QueryRow("SELECT COUNT(*) FROM reactions WHERE message_id=? AND user_id=? AND emoji=?", id, user, "👍").Scan(&count); err != nil || count > 1 || (count == 1) != want {
							t.Errorf("reaction %s/%s: %d want %t %v", id, user, count, want, err)
						}
					}
					check("control", actor.UserID, active)
					check("control", "peer", true)

					var before []byte
					if err := env.store.DB.QueryRow("SELECT send_attempt_digest FROM messages WHERE message_id='target'").Scan(&before); err != nil || len(before) != 32 {
						t.Fatalf("target digest: %d %v", len(before), err)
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
					if result, err := mutate("target"); err == nil || result != nil {
						t.Errorf("unauthorized reaction: %v %v", result, err)
					}
					stored, err := env.store.GetMessageByID("target")
					if err != nil || stored.Ciphertext != "original" || stored.Nonce != "nonce" || stored.Deleted {
						t.Errorf("denied reaction changed message: %+v %v", stored, err)
					}
					var after []byte
					if err := env.store.DB.QueryRow("SELECT send_attempt_digest FROM messages WHERE message_id='target'").Scan(&after); err != nil || !bytes.Equal(before, after) {
						t.Errorf("denied reaction changed digest: %v", err)
					}
					check("target", actor.UserID, !active)
					check("target", "peer", true)

				})
			}
		}
	}
}
