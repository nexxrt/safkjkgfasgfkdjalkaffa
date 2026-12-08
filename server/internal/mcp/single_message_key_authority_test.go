package mcp

import (
	"context"
	"fmt"
	"testing"
	"time"

	"hypercord/server/internal/store"
)

func TestAdmittedMCPSingleMessageRechecksAuthority(t *testing.T) {
	for _, deleted := range []bool{false, true} {
		for _, mode := range []string{"personal", "bot"} {
			for _, change := range []string{"revoked", "expired", "hash", "owner", "scope", "channel", "store_error", "disabled", "bot_scope", "bot_channel", "bot_device", "demoted"} {
				if mode == "personal" && (change == "bot_scope" || change == "bot_channel" || change == "bot_device") {
					continue
				}
				if mode == "bot" && (change == "demoted") {
					continue
				}
				t.Run(fmt.Sprintf("deleted_%t/%s/%s", deleted, mode, change), func(t *testing.T) {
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
						bot, raw, err = env.srv.CreateBot("actor", CreateBotParams{Username: "getfixture", Scopes: []string{ScopeChatRead}})
					} else {
						_, raw, err = env.srv.CreateMCPKeyForUser("peer", "actor", "get-fixture", []string{ScopeChatRead}, "", nil, 0)
					}
					if err != nil {
						t.Fatal(err)
					}
					actor, err := env.srv.AuthenticateKey(raw)
					if err != nil {
						t.Fatal(err)
					}
					get := env.srv.tools["chat_get_message"].Handler
					seed := func(id, ch string) {
						t.Helper()
						if _, _, err := env.store.InsertMessageForUser(store.Message{MessageID: id, ChannelID: ch, SenderUserID: "peer", SenderDeviceID: "historical-device", KeyEpoch: 1, Ciphertext: "fixture", Nonce: "nonce", CreatedAt: 1}, "admin"); err != nil {
							t.Fatal(err)
						}
					}
					seed("target", "general")
					seed("foreign", "other")
					if deleted {
						if err := env.store.DeleteMessageForUser("target", "peer", "admin"); err != nil {
							t.Fatal(err)
						}
					}
					read := func() (any, error) {
						return get(context.Background(), actor, map[string]any{"message_id": "target"})
					}
					got, err := read()
					if err != nil {
						t.Fatal(err)
					}
					msg := got.(map[string]any)["message"].(store.Message)
					wantCipher, wantNonce := "fixture", "nonce"
					if deleted {
						wantCipher, wantNonce = "", ""
					}
					if msg.MessageID != "target" || msg.ChannelID != "general" || msg.SenderUserID != "peer" || msg.Deleted != deleted || msg.Ciphertext != wantCipher || msg.Nonce != wantNonce || msg.Seq <= 0 {
						t.Fatalf("positive envelope: %+v", msg)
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
						t.Errorf("unauthorized single message: %v %v", result, err)
					}

				})
			}
		}
	}
}

// A request admitted with a restricted grant must not acquire an expanded
// channel set while it is in flight.
func TestAdmittedMCPSingleMessageDoesNotExpandChannelGrant(t *testing.T) {
	for _, mode := range []string{"personal", "bot"} {
		t.Run(mode, func(t *testing.T) {
			env := newTestEnv(t, nil)
			createUser(t, env.store, "actor", "actor", "admin")
			createUser(t, env.store, "peer", "peer", "admin")
			if err := env.store.CreateChannelWithACL(store.Channel{ChannelID: "other", Name: "other", CreatedBy: "peer", CreatedAt: 1}); err != nil {
				t.Fatal(err)
			}
			var raw string
			var err error
			var bot store.Bot
			if mode == "bot" {
				bot, raw, err = env.srv.CreateBot("actor", CreateBotParams{Username: "narrowfixture", Scopes: []string{ScopeChatRead}, AllowedChannels: []string{"general"}})
			} else {
				_, raw, err = env.srv.CreateMCPKeyForUser("peer", "actor", "narrow-fixture", []string{ScopeChatRead}, "", []string{"general"}, 0)
			}
			if err != nil {
				t.Fatal(err)
			}
			actor, err := env.srv.AuthenticateKey(raw)
			if err != nil {
				t.Fatal(err)
			}
			if len(actor.AllowedChannels) != 1 {
				t.Fatalf("admitted restrictions: %v", actor.AllowedChannels)
			}
			for _, ch := range []string{"general", "other"} {
				if _, _, err := env.store.InsertMessageForUser(store.Message{MessageID: ch + "-target", ChannelID: ch, SenderUserID: "peer", SenderDeviceID: "historical-device", KeyEpoch: 1, Ciphertext: "fixture", Nonce: "nonce", CreatedAt: 1}, "admin"); err != nil {
					t.Fatal(err)
				}
			}
			get := func(a *Actor, ch string) (any, error) {
				return env.srv.tools["chat_get_message"].Handler(context.Background(), a, map[string]any{"message_id": ch + "-target"})
			}
			if got, err := get(actor, "general"); err != nil || got == nil {
				t.Fatalf("allowed initial read: %v %v", got, err)
			}
			if got, err := get(actor, "other"); err == nil || got != nil {
				t.Fatalf("restricted initial read: %v %v", got, err)
			}
			// Expand both grants in storage; the admitted actor is unchanged.
			if _, err := env.store.DB.Exec("UPDATE mcp_api_keys SET allowed_channels_json='[]' WHERE key_id=?", actor.KeyID); err != nil {
				t.Fatal(err)
			}
			if mode == "bot" {
				v := []string{}
				if _, err := env.store.UpdateBot(bot.BotID, store.BotPatch{AllowedChannels: &v}, time.Now().Unix()); err != nil {
					t.Fatal(err)
				}
			}
			if got, err := get(actor, "other"); err == nil || got != nil {
				t.Errorf("expanded admitted grant: %v %v", got, err)
			}
			if got, err := get(actor, "general"); err != nil || got == nil {
				t.Errorf("allowed retained read: %v %v", got, err)
			}
			fresh, err := env.srv.AuthenticateKey(raw)
			if err != nil {
				t.Fatal(err)
			}
			if got, err := get(fresh, "other"); err != nil || got == nil {
				t.Errorf("fresh expanded read: %v %v", got, err)
			}
		})
	}
}
