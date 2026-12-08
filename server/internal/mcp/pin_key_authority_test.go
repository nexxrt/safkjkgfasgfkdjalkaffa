package mcp

import (
	"bytes"
	"context"
	"fmt"
	"testing"
	"time"

	"hypercord/server/internal/store"
)

func TestAdmittedMCPMessagePinRechecksAuthority(t *testing.T) {
	for _, pinned := range []bool{false, true} {
		for _, mode := range []string{"personal", "bot"} {
			for _, change := range []string{"revoked", "expired", "hash", "owner", "scope", "channel", "store_error", "disabled", "permission", "bot_scope", "bot_channel", "bot_device", "demoted"} {
				if mode == "personal" && (change == "bot_scope" || change == "bot_channel" || change == "bot_device") {
					continue
				}
				if mode == "bot" && (change == "demoted" || change == "permission") {
					continue
				}
				t.Run(fmt.Sprintf("pinned_%t/%s/%s", pinned, mode, change), func(t *testing.T) {
					env := newTestEnv(t, nil)
					role := "admin"
					if change == "permission" {
						role = "member"
					}
					createUser(t, env.store, "actor", "actor", role)
					createUser(t, env.store, "peer", "peer", "admin")
					if err := env.store.CreateChannelWithACL(store.Channel{ChannelID: "other", Name: "other", CreatedBy: "peer", CreatedAt: 1}); err != nil {
						t.Fatal(err)
					}
					var raw string
					var bot store.Bot
					var err error
					if mode == "bot" {
						bot, raw, err = env.srv.CreateBot("actor", CreateBotParams{Username: "pinfixture"})
					} else {
						_, raw, err = env.srv.CreateMCPKeyForUser("peer", "actor", "pin-fixture", []string{ScopeChatWrite}, "", nil, 0)
					}
					if err != nil {
						t.Fatal(err)
					}
					actor, err := env.srv.AuthenticateKey(raw)
					if err != nil {
						t.Fatal(err)
					}
					pin := env.srv.tools["chat_pin_message"].Handler
					for _, id := range []string{"control", "target"} {
						_, _, err := env.store.InsertMessageForUser(store.Message{MessageID: id, ChannelID: "general", SenderUserID: "peer", SenderDeviceID: "historical-device", KeyEpoch: 1, Ciphertext: "original", Nonce: "nonce", CreatedAt: 1}, "admin")
						if err != nil {
							t.Fatal(err)
						}
						if !pinned {
							if err := env.store.PinMessageForUser(id, "peer", "admin", true); err != nil {
								t.Fatal(err)
							}
						}
					}
					mutate := func(id string) (any, error) {
						return pin(context.Background(), actor, map[string]any{"message_id": id, "pinned": pinned})
					}
					if _, err := mutate("control"); err != nil {
						t.Fatal(err)
					}
					control, err := env.store.GetMessageByID("control")
					if err != nil || control.Pinned != pinned {
						t.Fatalf("positive pin: %+v %v", control, err)
					}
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
					case "permission":
						_, err = env.store.UpdateUserPermissions(actor.UserID, map[string]bool{"can_pin_messages": false})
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
						t.Errorf("unauthorized pin: %v %v", result, err)
					}
					stored, err := env.store.GetMessageByID("target")
					if err != nil || stored.Ciphertext != "original" || stored.Nonce != "nonce" || stored.Pinned == pinned {
						t.Errorf("denied pin persisted: %+v %v", stored, err)
					}
					var after []byte
					if err := env.store.DB.QueryRow("SELECT send_attempt_digest FROM messages WHERE message_id='target'").Scan(&after); err != nil || !bytes.Equal(before, after) {
						t.Errorf("denied pin changed digest: %v", err)
					}
					if got, err := mutate("control"); err == nil || got != nil {
						t.Errorf("unauthorized repeat pin: %v %v", got, err)
					}

				})
			}
		}
	}
}
