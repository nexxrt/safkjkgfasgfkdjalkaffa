package mcp

import (
	"context"
	"testing"
	"time"

	"hypercord/server/internal/store"
)

func TestAdmittedMCPMessageEditRechecksAuthority(t *testing.T) {
	for _, mode := range []string{"personal", "bot"} {
		for _, change := range []string{"revoked", "expired", "hash", "owner", "scope", "channel", "store_error", "disabled", "permission", "bot_scope", "bot_channel", "bot_device", "demoted"} {
			if mode == "personal" && (change == "bot_scope" || change == "bot_channel" || change == "bot_device") {
				continue
			}
			if mode == "bot" && (change == "demoted" || change == "permission") {
				continue
			}
			t.Run(mode+"/"+change, func(t *testing.T) {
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
					bot, raw, err = env.srv.CreateBot("actor", CreateBotParams{Username: "editfixture"})
				} else {
					_, raw, err = env.srv.CreateMCPKeyForUser("peer", "actor", "edit-fixture", []string{ScopeChatWrite}, "", nil, 0)
				}
				if err != nil {
					t.Fatal(err)
				}
				actor, err := env.srv.AuthenticateKey(raw)
				if err != nil {
					t.Fatal(err)
				}
				send := env.srv.tools["chat_send_message"].Handler
				edit := env.srv.tools["chat_edit_message"].Handler
				for _, id := range []string{"control", "target"} {
					if _, err := send(context.Background(), actor, map[string]any{"message_id": id, "channel_id": "general", "ciphertext": "original", "nonce": "nonce"}); err != nil {
						t.Fatal(err)
					}
				}
				mutate := func(id string) (any, error) {
					return edit(context.Background(), actor, map[string]any{"message_id": id, "ciphertext": "changed", "nonce": "changed-nonce"})
				}
				if _, err := mutate("control"); err != nil {
					t.Fatal(err)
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
					_, err = env.store.UpdateUserPermissions(actor.UserID, map[string]bool{"can_edit_own_messages": false})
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
					t.Errorf("unauthorized edit: %v %v", result, err)
				}
				stored, err := env.store.GetMessageByID("target")
				if err != nil || stored.Ciphertext != "original" || stored.Nonce != "nonce" || stored.EditedAt != nil {
					t.Errorf("denied edit persisted: %+v %v", stored, err)
				}
			})
		}
	}
}
