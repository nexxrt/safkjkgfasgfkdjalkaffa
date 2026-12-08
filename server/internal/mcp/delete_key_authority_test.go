package mcp

import (
	"bytes"
	"context"
	"fmt"
	"testing"
	"time"

	"hypercord/server/internal/store"
)

func TestAdmittedMCPMessageDeleteRechecksAuthority(t *testing.T) {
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
					bot, raw, err = env.srv.CreateBot("actor", CreateBotParams{Username: "deletefixture"})
				} else {
					_, raw, err = env.srv.CreateMCPKeyForUser("peer", "actor", "delete-fixture", []string{ScopeChatWrite}, "", nil, 0)
				}
				if err != nil {
					t.Fatal(err)
				}
				actor, err := env.srv.AuthenticateKey(raw)
				if err != nil {
					t.Fatal(err)
				}
				send := env.srv.tools["chat_send_message"].Handler
				deleteMessage := env.srv.tools["chat_delete_message"].Handler
				for _, id := range []string{"control", "target"} {
					if _, err := send(context.Background(), actor, map[string]any{"message_id": id, "channel_id": "general", "ciphertext": "original", "nonce": "nonce"}); err != nil {
						t.Fatal(err)
					}
				}
				mutate := func(id string) (any, error) {
					return deleteMessage(context.Background(), actor, map[string]any{"message_id": id})
				}
				if _, err := mutate("control"); err != nil {
					t.Fatal(err)
				}
				control, err := env.store.GetMessageByID("control")
				if err != nil || !control.Deleted || control.Ciphertext != "" || control.Nonce != "" {
					t.Fatalf("positive deletion: %+v %v", control, err)
				}
				var digestBefore []byte
				if err := env.store.DB.QueryRow("SELECT send_attempt_digest FROM messages WHERE message_id='target'").Scan(&digestBefore); err != nil || len(digestBefore) != 32 {
					t.Fatalf("target digest: %d %v", len(digestBefore), err)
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
					_, err = env.store.UpdateUserPermissions(actor.UserID, map[string]bool{"can_delete_own_messages": false})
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
					t.Errorf("unauthorized deletion: %v %v", result, err)
				}
				stored, err := env.store.GetMessageByID("target")
				if err != nil || stored.Ciphertext != "original" || stored.Nonce != "nonce" || stored.Deleted {
					t.Errorf("denied deletion persisted: %+v %v", stored, err)
				}
				var digestAfter []byte
				if err := env.store.DB.QueryRow("SELECT send_attempt_digest FROM messages WHERE message_id='target'").Scan(&digestAfter); err != nil || !bytes.Equal(digestBefore, digestAfter) {
					t.Errorf("denied deletion changed digest: %v", err)
				}
				if got, err := mutate("control"); err == nil || got != nil {
					t.Errorf("unauthorized repeat deletion: %v %v", got, err)
				}

			})
		}
	}
}

func TestMCPDeleteOwnAndOtherAuthority(t *testing.T) {
	env := newTestEnv(t, nil)
	createUser(t, env.store, "actor", "actor", "member")
	createUser(t, env.store, "peer", "peer", "admin")
	_, raw, err := env.srv.CreateMCPKeyForUser("peer", "actor", "delete-fixture", []string{ScopeChatWrite}, "", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	actor, err := env.srv.AuthenticateKey(raw)
	if err != nil {
		t.Fatal(err)
	}
	for i, tc := range []struct {
		name                      string
		own, other, foreign, want bool
	}{
		{"own-only", true, false, false, true},
		{"own-only-foreign", true, false, true, false},
		{"other-only", false, true, true, true},
		{"other-only-own", false, true, false, false},
		{"neither", false, false, false, false},
		{"both-foreign", true, true, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := fmt.Sprintf("delete-policy-%d", i)
			sender := "actor"
			if tc.foreign {
				sender = "peer"
			}
			if _, _, err := env.store.InsertMessageForUser(store.Message{MessageID: id, ChannelID: "general", SenderUserID: sender, SenderDeviceID: "historical-device", KeyEpoch: 1, Ciphertext: "fixture", Nonce: "nonce", CreatedAt: 1}, "member"); err != nil {
				t.Fatal(err)
			}
			if _, err := env.store.UpdateUserPermissions("actor", map[string]bool{"can_delete_own_messages": tc.own, "can_delete_any_messages": tc.other}); err != nil {
				t.Fatal(err)
			}
			got, err := env.srv.tools["chat_delete_message"].Handler(context.Background(), actor, map[string]any{"message_id": id})
			if (err == nil && got != nil) != tc.want {
				t.Errorf("deletion: %v %v", got, err)
			}
			m, err := env.store.GetMessageByID(id)
			if err != nil || m.Deleted != tc.want {
				t.Fatalf("persisted policy: %+v %v", m, err)
			}
			var digest []byte
			if err := env.store.DB.QueryRow("SELECT send_attempt_digest FROM messages WHERE message_id=?", id).Scan(&digest); err != nil {
				t.Fatal(err)
			}
			if tc.want && (m.Ciphertext != "" || m.Nonce != "" || digest != nil) {
				t.Fatal("deleted payload/digest retained")
			}
			if !tc.want && (m.Ciphertext != "fixture" || m.Nonce != "nonce" || len(digest) != 32) {
				t.Fatal("denied delete altered payload/digest")
			}
		})
	}
}
