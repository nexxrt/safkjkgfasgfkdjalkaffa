package mcp

import (
	"context"
	"testing"
	"time"

	"hypercord/server/internal/store"
)

func TestAdmittedBotSendRechecksAuthority(t *testing.T) {
	for _, mode := range []string{"direct", "self_delegate", "admin_delegate"} {
		for _, change := range []string{"key_revoked", "key_expired", "key_scope", "key_channel", "bot_disabled", "bot_scope", "bot_channel", "device_revoked", "initiator_demoted"} {
			if change == "initiator_demoted" && mode != "admin_delegate" {
				continue
			}
			t.Run(mode+"/"+change, func(t *testing.T) {
				env := newTestEnv(t, nil)
				createUser(t, env.store, "admin", "admin", "admin")
				createUser(t, env.store, "peer", "peer", "admin")
				if err := env.store.CreateChannelWithACL(store.Channel{ChannelID: "other", Name: "other", CreatedBy: "peer", CreatedAt: 1}); err != nil {
					t.Fatal(err)
				}
				bot, raw, err := env.srv.CreateBot("admin", CreateBotParams{Username: "fixturebot"})
				if err != nil {
					t.Fatal(err)
				}
				if mode == "admin_delegate" {
					_, raw, err = env.srv.CreateMCPKeyForUser("admin", "admin", "fixture", []string{ScopeChatWrite}, "", nil, 0)
					if err != nil {
						t.Fatal(err)
					}
				}
				actor, err := env.srv.AuthenticateKey(raw)
				if err != nil {
					t.Fatal(err)
				}
				tool := "bots_send_message"
				if mode == "direct" {
					tool = "chat_send_message"
				}
				send := func(id string) (any, error) {
					return env.srv.tools[tool].Handler(context.Background(), actor, map[string]any{"bot_id": bot.BotID, "message_id": id, "channel_id": "general", "ciphertext": "fixture", "nonce": "nonce"})
				}
				if _, err := send("control"); err != nil {
					t.Fatal(err)
				}
				if _, err := send("control"); err != nil {
					t.Fatal(err)
				}
				switch change {
				case "key_revoked":
					err = env.store.RevokeMCPAPIKey(actor.KeyID, time.Now().Unix())
				case "key_expired":
					_, err = env.store.DB.Exec("UPDATE mcp_api_keys SET expires_at=1 WHERE key_id=?", actor.KeyID)
				case "key_scope":
					_, err = env.store.DB.Exec("UPDATE mcp_api_keys SET scopes_json='[]' WHERE key_id=?", actor.KeyID)
				case "key_channel":
					_, err = env.store.DB.Exec("UPDATE mcp_api_keys SET allowed_channels_json='[\"other\"]' WHERE key_id=?", actor.KeyID)
				case "bot_disabled":
					v := false
					_, err = env.store.UpdateBot(bot.BotID, store.BotPatch{Enabled: &v}, time.Now().Unix())
				case "bot_scope":
					v := []string{ScopeChatRead}
					_, err = env.store.UpdateBot(bot.BotID, store.BotPatch{Scopes: &v}, time.Now().Unix())
				case "bot_channel":
					v := []string{"other"}
					_, err = env.store.UpdateBot(bot.BotID, store.BotPatch{AllowedChannels: &v}, time.Now().Unix())
				case "device_revoked":
					err = env.store.RevokeDevice(bot.UserID, "bot-"+bot.BotID)
				case "initiator_demoted":
					err = env.store.UpdateUserRole("admin", "member")
				}
				if err != nil {
					t.Fatal(err)
				}
				if got, err := send("target"); err == nil || got != nil {
					t.Errorf("unauthorized new send: %v %v", got, err)
				}
				if got, err := send("control"); err == nil || got != nil {
					t.Errorf("unauthorized retry: %v %v", got, err)
				}
				var n int
				if err := env.store.DB.QueryRow("SELECT COUNT(*) FROM messages WHERE message_id='target'").Scan(&n); err != nil || n != 0 {
					t.Errorf("denied send persisted: %d %v", n, err)
				}
			})
		}
	}
}
